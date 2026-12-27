import { parsePointTo, validAddress } from "./dns-help";
import type { CheckedName, CheckedNameServers, CheckProblem, CheckState, PointTo } from "./dns-help";
import type { CheckedDs, DsRecord, DsState } from "./dnssec";

// Client for "Check now" on a website's Main domain card (Domains and SSL):
// GET /api/v1/websites/sites/{account_id}/dns-check, which asks DNS, from
// this server, what the names the card lists point at right now
// (internal/api/dns_check.go). The server looks up only the website's own
// names, so nothing but the website's id is sent. The words for each answer
// are in dns-help.ts; this module reads the answer strictly and says what
// went wrong when there is none.

export interface DnsCheck {
  // When the server looked, RFC 3339 in UTC.
  checked_at: string;
  // The address the answers were compared with: this server's public one.
  point_to: PointTo;
  names: CheckedName[];
  // The domain's name servers against the hosted zone's own; only while this
  // server hosts the domain's zone and could read it.
  name_servers?: CheckedNameServers;
  // The DS records at the domain's registrar, against the same zone.
  ds?: CheckedDs;
}

// The server lists at most this many addresses for a name, and name servers
// and DS records for a domain.
export const maxAddresses = 16;
// The server answers within a few seconds (its lookups stop after 4); this
// leaves room for a slow network.
export const checkTimeoutMs = 15000;

// ---- Reading the server's answer ----------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
export const validAccountId = (v: unknown): v is string => text(v) && /^[a-f0-9]{32}$/.test(v);

// A website's domain as the server keeps it: a lowercase host name of two
// or more labels (validDomain in site-domains-api.ts).
function validName(s: string): boolean {
  if (s.length === 0 || s.length > 253 || /^[0-9.]+$/.test(s)) return false;
  const labels = s.split(".");
  return labels.length >= 2 && labels.every((l) => l.length > 0 && l.length <= 63 && /^[a-z0-9-]+$/.test(l) && !l.startsWith("-") && !l.endsWith("-"));
}

// A name server as DNS gives it: any host name, underscores included.
const validHost = (s: string): boolean => s.length <= 253 && /^[a-z0-9_-]+(\.[a-z0-9_-]+)*$/.test(s);

const states: readonly CheckState[] = ["points_here", "partly_here", "points_elsewhere", "no_record", "not_checked"];
const problems: readonly CheckProblem[] = ["timeout", "failed"];

// Text from the server for Technical details: no control characters, and
// short enough for the screen.
function serverText(v: unknown, limit = 600): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// One name's answer, or undefined when its parts do not agree with its
// state. ours is the address the server compared with.
export function parseCheckedName(v: unknown, ours: string, nameOk = validName): CheckedName | undefined {
  // The second name server's name was compared with that server's address.
  if (object(v) && v.point_to !== undefined) {
    const { point_to, ...rest } = v;
    if (!text(point_to) || !validAddress(point_to)) return undefined;
    const name = parseCheckedName(rest, point_to, nameOk);
    return name && { ...name, second: point_to };
  }
  if (!object(v) || !text(v.name) || !nameOk(v.name) || !states.includes(v.state as CheckState)) return undefined;
  const state = v.state as CheckState;
  const list = v.addresses;
  if (!Array.isArray(list) || list.length > maxAddresses || !list.every((a) => text(a) && validAddress(a)) || new Set(list).size !== list.length) return undefined;
  const addresses = list as string[];
  const here = addresses.includes(ours);
  if (state === "not_checked") {
    if (!problems.includes(v.problem as CheckProblem) || !text(v.technical)) return undefined;
    return { name: v.name, state, addresses, problem: v.problem as CheckProblem, technical: serverText(v.technical) };
  }
  if (v.problem !== undefined || v.technical !== undefined) return undefined;
  switch (state) {
    case "points_here": if (addresses.length !== 1 || !here) return undefined; break;
    // Only ours, or ours missing from a list the server did not cut short,
    // cannot be "here and elsewhere".
    case "partly_here": if (addresses.length < 2 || (!here && addresses.length < maxAddresses)) return undefined; break;
    case "points_elsewhere": if (addresses.length === 0 || here) return undefined; break;
    case "no_record": if (addresses.length !== 0) return undefined; break;
  }
  return { name: v.name, state, addresses };
}

const hostList = (v: unknown): v is string[] => Array.isArray(v) && v.length <= maxAddresses && v.every((s) => text(s) && validHost(s)) && new Set(v).size === v.length;

// The name servers' part, or undefined when its parts do not agree.
export function parseNameServers(v: unknown, ours: string): CheckedNameServers | undefined {
  if (!object(v) || !states.includes(v.state as CheckState) || !hostList(v.expected) || !hostList(v.found) || v.expected.length === 0 || !Array.isArray(v.addresses)) return undefined;
  const state = v.state as CheckState;
  const { expected, found } = v;
  const addresses: CheckedName[] = [];
  for (const item of v.addresses) {
    const name = parseCheckedName(item, ours, validHost);
    if (!name || name.name !== expected[addresses.length]) return undefined;
    addresses.push(name);
  }
  // One for each expected name server, or none at all.
  if (addresses.length !== 0 && addresses.length !== expected.length) return undefined;
  const answer = { state, expected: [...expected], found: [...found], addresses };
  if (state === "not_checked") {
    if (!problems.includes(v.problem as CheckProblem) || !text(v.technical)) return undefined;
    return { ...answer, problem: v.problem as CheckProblem, technical: serverText(v.technical) };
  }
  if (v.problem !== undefined || v.technical !== undefined) return undefined;
  const known = found.filter((name) => expected.includes(name)).length;
  const same = known === expected.length && known === found.length;
  switch (state) {
    case "points_here": if (!same) return undefined; break;
    // None of the zone's is "partly" only in a list the server cut short.
    case "partly_here": if (same || found.length === 0 || (known === 0 && found.length < maxAddresses)) return undefined; break;
    case "points_elsewhere": if (found.length === 0 || known > 0) return undefined; break;
    case "no_record": if (found.length !== 0) return undefined; break;
  }
  return answer;
}

const whole = (v: unknown, most: number): v is number => Number.isInteger(v) && (v as number) >= 0 && (v as number) <= most;
const dsStates: readonly DsState[] = ["none", "fits", "does_not_fit", "not_checked"];

// The DS records' part, or undefined when its parts do not agree.
export function parseDs(v: unknown): CheckedDs | undefined {
  if (!object(v) || !dsStates.includes(v.state as DsState) || !Array.isArray(v.found) || v.found.length > maxAddresses) return undefined;
  const state = v.state as DsState;
  const found: DsRecord[] = [];
  for (const r of v.found) {
    if (!object(r) || !whole(r.key_tag, 65535) || !whole(r.algorithm, 255) || !whole(r.digest_type, 255) || !text(r.digest) || !/^([0-9a-f]{2}){1,512}$/.test(r.digest) || typeof r.fits !== "boolean" || (r.ignored !== undefined && r.ignored !== true)) return undefined;
    found.push({ key_tag: r.key_tag, algorithm: r.algorithm, digest_type: r.digest_type, digest: r.digest, fits: r.fits, ...(r.ignored ? { ignored: true } : {}) });
  }
  if ((state === "fits") !== found.some((r) => r.fits && !r.ignored) || (state === "does_not_fit" || state === "fits") !== found.length > 0) return undefined;
  if (v.ttl !== undefined && (!whole(v.ttl, 2 ** 32 - 1) || v.ttl === 0 || found.length === 0)) return undefined;
  if (state === "not_checked") {
    if (!problems.includes(v.problem as CheckProblem) || !text(v.technical)) return undefined;
    return { state, found, problem: v.problem as CheckProblem, technical: serverText(v.technical) };
  }
  if (v.problem !== undefined || v.technical !== undefined) return undefined;
  return { state, found, ...(v.ttl === undefined ? {} : { ttl: v.ttl as number }) };
}

export function parseDnsCheck(v: unknown): DnsCheck | undefined {
  if (!object(v) || !text(v.checked_at) || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(v.checked_at) || Number.isNaN(new Date(v.checked_at).getTime())) return undefined;
  const pointTo = parsePointTo(v.point_to);
  if (!pointTo || !Array.isArray(v.names) || v.names.length < 1 || v.names.length > 2) return undefined;
  const names: CheckedName[] = [];
  for (const item of v.names) {
    const name = parseCheckedName(item, pointTo.address);
    if (!name || names.some((n) => n.name === name.name)) return undefined;
    names.push(name);
  }
  // Both come with a zone hosted here, and neither without one.
  if ((v.name_servers === undefined) !== (v.ds === undefined)) return undefined;
  if (v.name_servers === undefined) return { checked_at: v.checked_at, point_to: pointTo, names };
  const servers = parseNameServers(v.name_servers, pointTo.address);
  const ds = parseDs(v.ds);
  return servers && ds && { checked_at: v.checked_at, point_to: pointTo, names, name_servers: servers, ds };
}

// ---- Errors -------------------------------------------------------------------

export const whatFailed = "The domain was not checked.";
const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". next is the admin's step and may name the
// server. customerNext is the part a customer's own login can do, where it
// differs; the screen then adds who to ask (problemFrom in
// websites/state.ts). undefined means next suits both. retryAfter: the
// seconds the server asked the panel to wait (429).
export class DnsCheckApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly customerNext: string | undefined;
  readonly technical: string;
  readonly retryAfter: number | undefined;
  constructor(status: number, why: string, next: string, technical: string, customerNext?: string, retryAfter?: number) {
    super(whatFailed);
    this.name = "DnsCheckApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext; this.retryAfter = retryAfter;
  }
}

// Retry-After in whole seconds, as the server sends it; undefined for any
// other form.
export function retryAfterSeconds(value: string | null): number | undefined {
  if (value === null || !/^[0-9]{1,4}$/.test(value.trim())) return undefined;
  return Math.max(1, Number(value.trim()));
}

// What a wait is, as the next step says it.
export const waitStep = (seconds?: number) => seconds === undefined
  ? "Wait a few seconds, then check again."
  : `Wait ${seconds} ${seconds === 1 ? "second" : "seconds"}, then check again.`;

function explain(status: number, detail: string, retryAfter?: number): { why: string; next: string; customerNext?: string } {
  switch (status) {
    case 400: case 415: return { why: detail || "The server could not read the request.", next: versions, customerNext: "Reload the page." };
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then check again." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: detail || "That website was not found.", next: "Go back to Websites and choose it again. If it is not listed, it was removed." };
    // No public address to compare with, or the website is partly deleted:
    // the page as it is now says which, and what to do.
    case 409: return { why: detail || "The website cannot be checked now.", next: "Reload the page to see the website as it is now." };
    case 429: return { why: detail || "The domain was checked a moment ago.", next: waitStep(retryAfter) };
    case 503: return { why: detail || "A part of the server that this needs is not available right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: "Try again in a minute." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log.", customerNext: "Try again." };
  }
}

// ---- The request --------------------------------------------------------------

export async function checkDns(accountId: string, options: { signal?: AbortSignal; timeoutMs?: number } = {}): Promise<DnsCheck> {
  if (!validAccountId(accountId)) throw new DnsCheckApiError(404, "This address does not point to a website.", "Go back to Websites and choose the website there.", "account id in the address is not 32 lowercase hex characters; nothing was sent");
  const url = `/api/v1/websites/sites/${accountId}/dns-check`;
  const where = `GET ${url}`;
  const timeoutMs = options.timeoutMs ?? checkTimeoutMs;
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
      if (timedOut) throw new DnsCheckApiError(0, `The server did not answer within ${seconds} seconds.`, "Try again. If it keeps happening, check the server's load.", `${where}: no answer within ${seconds} s`, "Try again.");
      const cancelled = Boolean(options.signal?.aborted);
      throw new DnsCheckApiError(0, cancelled ? "The check was cancelled." : "The panel could not reach its server.", "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}`, "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? serverText(problem.errors[0].message, 300) : "";
      const detail = serverText(problem.detail, 900);
      const retryAfter = response.status === 429 ? retryAfterSeconds(response.headers.get("Retry-After")) : undefined;
      const { why, next, customerNext } = explain(response.status, detail, retryAfter);
      const said = detail && why !== detail ? `; the server said: ${detail}` : "";
      const wait = response.status === 429 ? `; Retry-After ${response.headers.get("Retry-After") ?? "not sent"}` : "";
      throw new DnsCheckApiError(response.status, why, next, `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${first ? `; ${first}` : ""}${said}${wait}`, customerNext, retryAfter);
    }
    const check = parseDnsCheck(value);
    if (!check) throw new DnsCheckApiError(0, "The server's answer was not in the form the panel expects.", versions, `${where}: response did not match the dns-check contract`, "Reload the page.");
    return check;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}
