import { retryAfterSeconds, validAccountId, waitStep } from "./dns-check-api";

// Client for Mail health on a website's Email page:
// GET /api/v1/websites/sites/{account_id}/email/health, which looks up the
// domain's MX, SPF, DKIM and DMARC records and the reverse name of this
// server's address, and says whether mail from the domain should reach
// inboxes (internal/api/website_mail_health.go). Only the website's id is
// sent. The words for each answer are in mail-health.ts; this module reads
// the answer strictly and says what went wrong when there is none.

export type MailCheckKind = "mx" | "spf" | "dkim" | "dmarc" | "ptr";
export type MailCheckState = "ok" | "fix" | "not_checked";
export type MailVerdict = "ok" | "spam" | "refused" | "unknown";
export type MailZone = "hosted" | "elsewhere" | "unread";
export type MailProblem = "missing" | "elsewhere" | "partly" | "no_mail" | "several" | "not_allowed" | "too_many_lookups" | "broken" | "different" | "pending" | "not_back" | "no_address" | "timeout" | "failed";
export type MailNote = "policy_none" | "needs_mx" | "other_name";
export interface MailRecord { name: string; type: "MX" | "TXT" | "PTR"; value: string }

export interface MailCheck {
  check: MailCheckKind;
  state: MailCheckState;
  problem?: MailProblem;
  note?: MailNote;
  // The name looked up; empty when there was nothing to look up.
  name: string;
  // Who answered: the domain's own name server, or this server's resolver,
  // which may keep an answer from before a change.
  source?: "name_server" | "resolver";
  // What DNS gave, as it gave it.
  found: string[];
  // With fix: the records that put it right.
  records: MailRecord[];
  // What went wrong, in the resolver's words.
  technical?: string;
}

export interface MailHealth {
  checked_at: string;
  domain: string;
  mail_host: string;
  address?: string;
  verdict: MailVerdict;
  to_fix: number;
  zone: MailZone;
  name_server?: string;
  fallback?: string;
  checks: MailCheck[];
}

export const mailChecks: readonly MailCheckKind[] = ["mx", "spf", "dkim", "dmarc", "ptr"];
// The server lists at most this many values for a check, each at most this
// long.
export const maxFound = 16;
const maxValue = 4096;
// The server answers within a few seconds (its lookups stop after 4); this
// leaves room for a slow network.
export const healthTimeoutMs = 15000;

// ---- Reading the server's answer ----------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const optional = (v: unknown, ok: (s: string) => boolean) => v === undefined || (text(v) && ok(v));
// A host name as DNS gives it, underscores included (_dmarc, a DKIM key's
// name), lowercase, without the final dot.
const hostName = (s: string) => s.length > 0 && s.length <= 253 && /^[a-z0-9_-]+(\.[a-z0-9_-]+)+$/.test(s);
const ipv4 = (s: string) => /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/.test(s);

function serverText(v: unknown, limit = 900): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// Which problems and notes go with which check and state.
const fixes: Record<MailCheckKind, readonly MailProblem[]> = {
  mx: ["missing", "elsewhere", "partly", "no_mail"],
  spf: ["missing", "several", "not_allowed", "too_many_lookups", "broken"],
  dkim: ["missing", "different"],
  dmarc: ["missing", "several", "broken"],
  ptr: ["missing", "not_back"],
};
const unchecked: Record<MailCheckKind, readonly MailProblem[]> = {
  mx: ["timeout", "failed"],
  spf: ["timeout", "failed", "no_address"],
  dkim: ["timeout", "failed", "pending"],
  dmarc: ["timeout", "failed"],
  ptr: ["timeout", "failed", "no_address"],
};
const okNotes: Partial<Record<MailCheckKind, MailNote>> = { dmarc: "policy_none", ptr: "other_name" };
const recordTypes: Record<MailCheckKind, MailRecord["type"]> = { mx: "MX", spf: "TXT", dkim: "TXT", dmarc: "TXT", ptr: "PTR" };

function parseRecords(v: unknown, kind: MailCheckKind): MailRecord[] | undefined {
  if (v === undefined) return [];
  if (!Array.isArray(v) || v.length === 0 || v.length > 8) return undefined;
  const out: MailRecord[] = [];
  for (const r of v) {
    if (!object(r) || r.type !== recordTypes[kind] || !text(r.name) || !(r.name === "@" || /^[a-z0-9_.-]{1,253}$/.test(r.name)) || !text(r.value) || r.value.length === 0 || r.value.length > maxValue) return undefined;
    out.push({ name: r.name, type: recordTypes[kind], value: r.value });
  }
  return out;
}

export function parseMailCheck(v: unknown, kind: MailCheckKind): MailCheck | undefined {
  if (!object(v) || v.check !== kind || !text(v.name)) return undefined;
  const state = v.state;
  if (state !== "ok" && state !== "fix" && state !== "not_checked") return undefined;
  const list = v.found;
  if (!Array.isArray(list) || list.length > maxFound || !list.every((s) => text(s) && s.length <= maxValue)) return undefined;
  if (v.source !== undefined && v.source !== "name_server" && v.source !== "resolver") return undefined;
  const records = parseRecords(v.records, kind);
  if (!records || !optional(v.technical, () => true)) return undefined;
  const problem = v.problem as MailProblem | undefined, note = v.note as MailNote | undefined;
  switch (state) {
    case "ok": if (problem !== undefined || records.length > 0 || (note !== undefined && okNotes[kind] !== note)) return undefined; break;
    case "fix":
      if (problem === undefined || !fixes[kind].includes(problem)) return undefined;
      if (note !== undefined && !(kind === "spf" && problem === "not_allowed" && note === "needs_mx")) return undefined;
      break;
    case "not_checked": if (problem === undefined || !unchecked[kind].includes(problem) || note !== undefined || records.length > 0) return undefined; break;
  }
  // Only "no address" has no name to look up.
  if (problem === "no_address" ? v.name !== "" && !hostName(v.name) : !hostName(v.name)) return undefined;
  return {
    check: kind, state, name: v.name, found: list.map((s: string) => serverText(s, maxValue)), records,
    ...(problem ? { problem } : {}), ...(note ? { note } : {}), ...(v.source ? { source: v.source as MailCheck["source"] } : {}),
    ...(text(v.technical) && v.technical !== "" ? { technical: serverText(v.technical) } : {}),
  };
}

// What the server's verdict must be for these checks (mailVerdict in Go).
export function verdictOf(checks: readonly Pick<MailCheck, "check" | "state">[]): MailVerdict {
  const state = (kind: MailCheckKind) => checks.find((c) => c.check === kind)?.state;
  if (state("ptr") === "fix" || (state("spf") === "fix" && state("dkim") === "fix")) return "refused";
  if (checks.some((c) => c.state === "fix")) return "spam";
  if (checks.some((c) => c.state === "not_checked")) return "unknown";
  return "ok";
}

export function parseMailHealth(v: unknown): MailHealth | undefined {
  if (!object(v) || !text(v.checked_at) || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(v.checked_at) || Number.isNaN(new Date(v.checked_at).getTime())) return undefined;
  if (!text(v.domain) || !hostName(v.domain) || !text(v.mail_host) || !hostName(v.mail_host) || !optional(v.address, ipv4) || !optional(v.name_server, hostName) || !optional(v.fallback, (s) => s !== "")) return undefined;
  if (v.zone !== "hosted" && v.zone !== "elsewhere" && v.zone !== "unread") return undefined;
  if (!Array.isArray(v.checks) || v.checks.length !== mailChecks.length) return undefined;
  const checks: MailCheck[] = [];
  for (const [index, kind] of mailChecks.entries()) {
    const check = parseMailCheck(v.checks[index], kind);
    if (!check) return undefined;
    checks.push(check);
  }
  const toFix = checks.filter((c) => c.state === "fix").length;
  if (v.to_fix !== toFix || v.verdict !== verdictOf(checks)) return undefined;
  // Without this server's address there is nothing to compare SPF and PTR with.
  if ((v.address === undefined) !== (checks[4].problem === "no_address")) return undefined;
  return {
    checked_at: v.checked_at, domain: v.domain, mail_host: v.mail_host, verdict: v.verdict as MailVerdict, to_fix: toFix, zone: v.zone, checks,
    ...(text(v.address) ? { address: v.address } : {}), ...(text(v.name_server) ? { name_server: v.name_server } : {}), ...(text(v.fallback) ? { fallback: serverText(v.fallback) } : {}),
  };
}

// ---- Errors -------------------------------------------------------------------

export const whatFailed = "The mail was not checked.";
const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";

// As DnsCheckApiError: message is what happened; why and next are shown
// under it; technical goes under "Technical details". customerNext is the
// part a customer's own login can do, where it differs. retryAfter: the
// seconds the server asked the panel to wait (429).
export class MailHealthApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly customerNext: string | undefined;
  readonly technical: string;
  readonly retryAfter: number | undefined;
  constructor(status: number, why: string, next: string, technical: string, customerNext?: string, retryAfter?: number) {
    super(whatFailed);
    this.name = "MailHealthApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext; this.retryAfter = retryAfter;
  }
}

// The server's 409, 429 and 503 sentences end with what to do, so their step
// stands alone.
function explain(status: number, detail: string, retryAfter?: number): { why: string; next: string; customerNext?: string } {
  switch (status) {
    case 400: case 415: return { why: detail || "The server could not read the request.", next: versions, customerNext: "Reload the page." };
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then check again." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: detail || "That website was not found.", next: "Go back to Websites and choose it again. If it is not listed, it was removed." };
    case 409: return detail ? { why: detail, next: "" } : { why: "The website's mail cannot be checked now.", next: "Reload the page to see the website as it is now." };
    case 429: return retryAfter === undefined && detail ? { why: detail, next: "" } : { why: detail.replace(/ Wait a few seconds, then check again\.$/, "") || "The mail was checked a moment ago.", next: waitStep(retryAfter) };
    case 503: return detail ? { why: detail, next: "" } : { why: "A part of the server that this needs is not available right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: "Try again in a minute." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log.", customerNext: "Try again." };
  }
}

// ---- The request --------------------------------------------------------------

export async function checkMailHealth(accountId: string, options: { signal?: AbortSignal; timeoutMs?: number } = {}): Promise<MailHealth> {
  if (!validAccountId(accountId)) throw new MailHealthApiError(404, "This address does not point to a website.", "Go back to Websites and choose the website there.", "account id in the address is not 32 lowercase hex characters; nothing was sent");
  const url = `/api/v1/websites/sites/${accountId}/email/health`;
  const where = `GET ${url}`;
  const timeoutMs = options.timeoutMs ?? healthTimeoutMs;
  const seconds = Math.round(timeoutMs / 1000);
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
      if (timedOut) throw new MailHealthApiError(0, `The server did not answer within ${seconds} seconds.`, "Try again. If it keeps happening, check the server's load.", `${where}: no answer within ${seconds} s`, "Try again.");
      const cancelled = Boolean(options.signal?.aborted);
      throw new MailHealthApiError(0, cancelled ? "The check was cancelled." : "The panel could not reach its server.", "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}`, "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? serverText(problem.errors[0].message, 300) : "";
      const detail = serverText(problem.detail);
      const retryAfter = response.status === 429 ? retryAfterSeconds(response.headers.get("Retry-After")) : undefined;
      const { why, next, customerNext } = explain(response.status, detail, retryAfter);
      const wait = response.status === 429 ? `; Retry-After ${response.headers.get("Retry-After") ?? "not sent"}` : "";
      throw new MailHealthApiError(response.status, why, next, `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${first ? `; ${first}` : ""}${wait}`, customerNext, retryAfter);
    }
    const health = parseMailHealth(value);
    if (!health) throw new MailHealthApiError(0, "The server's answer was not in the form the panel expects.", versions, `${where}: response did not match the mail health contract`, "Reload the page.");
    return health;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}
