import { validSession } from "./sites-api";

// Client for the web application firewall (internal/api/firewall.go): the
// server's setting on the Security page, one website's on its Protection
// page, and the requests it last matched. The server checks every value
// again; here a rule ID is checked before anything is sent, so the form can
// say what is wrong at the field.

export type FirewallMode = "detect" | "block";

export interface Firewall {
  // The server was set up with the firewall (the installer's --waf).
  offered: boolean;
  // Its module and rule set are on the server.
  ready: boolean;
  enabled: boolean;
  mode: FirewallMode;
  rule_set: string;
  // Customers and resellers may change it on their own websites.
  customers_may_change: boolean;
  revision: number;
}

export interface SiteFirewall {
  offered: boolean;
  server_enabled: boolean;
  server_mode: FirewallMode;
  // The server's firewall module and rule set are there (Firewall.ready).
  server_ready: boolean;
  // The session asking may change it: an admin always, a customer while
  // the admin lets customers change it.
  can_change: boolean;
  off: boolean;
  rules_off: number[];
  wordpress: boolean;
  revision: number;
}

export interface FirewallRuleMatch { id: number; message: string; matched?: string }
export interface FirewallEvent {
  at: string;
  account_id?: string;
  website?: string;
  host: string;
  address: string;
  // Empty, and 0, where the firewall's log does not have them.
  method: string;
  path: string;
  status: number;
  blocked: boolean;
  // 0 and empty with summary.
  rule_id: number;
  message: string;
  rules: FirewallRuleMatch[];
  // The log kept no rule's message: the request matched too many rules.
  summary: boolean;
  id: string;
}
export interface FirewallEvents { items: FirewallEvent[]; more: boolean }

export const firewallRoutes = {
  read: "GET /api/v1/websites/firewall",
  change: "POST /api/v1/websites/firewall",
  events: "GET /api/v1/websites/firewall/events",
  siteRead: "GET /api/v1/websites/sites/{account_id}/firewall",
  siteChange: "POST /api/v1/websites/sites/{account_id}/firewall",
  siteEvents: "GET /api/v1/websites/sites/{account_id}/firewall/events",
} as const;

export const maxRulesOff = 50;
const readTimeoutMs = 15000;
// A change runs the web server's config test and graceful restart.
const changeTimeoutMs = 11.5 * 60 * 1000;

// ---- Rule IDs ---------------------------------------------------------------------

// The rule set's attack and response rules, which a website may leave out;
// the same ranges the server allows (olsweb.WAFRuleAllowed).
export function ruleAllowed(id: number): boolean {
  return Number.isSafeInteger(id) && (id >= 911000 && id <= 944999 || id >= 950000 && id <= 956999);
}

// The rule IDs typed in a field, separated by spaces or commas: the list,
// or what is wrong with it in a sentence.
export function parseRuleIds(text: string): { ids: number[] } | { error: string } {
  const words = text.split(/[\s,]+/).filter(Boolean);
  const ids: number[] = [];
  for (const word of words) {
    if (!/^\d{6}$/.test(word) || !ruleAllowed(Number(word))) return { error: `${word.slice(0, 20)} is not a rule that can be switched off here. Use the six-digit ID of an attack rule, such as 942100, as it appears under Technical details.` };
    const id = Number(word);
    if (!ids.includes(id)) ids.push(id);
  }
  if (ids.length > maxRulesOff) return { error: `A website can switch off at most ${maxRulesOff} rules.` };
  return { ids: ids.sort((a, b) => a - b) };
}

// ---- Reading the server's answers -------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const line = (v: unknown, limit: number): v is string => text(v) && v.length <= limit && !/\p{Cc}/u.test(v);
// Text from a visitor's request: no control or format character (the
// Panel helper takes them out, such as a right-to-left override).
const requestText = (v: unknown, limit: number): v is string => line(v, limit) && !/\p{Cf}/u.test(v);
const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const positive = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) > 0;
const mode = (v: unknown): v is FirewallMode => v === "detect" || v === "block";
const flag = (v: unknown): v is boolean => typeof v === "boolean";

export function parseFirewall(v: unknown): Firewall | undefined {
  if (!object(v) || !flag(v.offered) || !flag(v.ready) || !flag(v.enabled) || !mode(v.mode) || !line(v.rule_set, 80) || !flag(v.customers_may_change) || !positive(v.revision)) return undefined;
  return { offered: v.offered, ready: v.ready, enabled: v.enabled, mode: v.mode, rule_set: v.rule_set, customers_may_change: v.customers_may_change, revision: v.revision };
}

export function parseSiteFirewall(v: unknown): SiteFirewall | undefined {
  if (!object(v) || !flag(v.offered) || !flag(v.server_enabled) || !mode(v.server_mode) || !flag(v.server_ready) || !flag(v.can_change) || !flag(v.off) || !flag(v.wordpress) || !positive(v.revision)) return undefined;
  if (!Array.isArray(v.rules_off) || v.rules_off.length > maxRulesOff || !v.rules_off.every((id) => ruleAllowed(id as number))) return undefined;
  return { offered: v.offered, server_enabled: v.server_enabled, server_mode: v.server_mode, server_ready: v.server_ready, can_change: v.can_change, off: v.off, rules_off: [...v.rules_off as number[]], wordpress: v.wordpress, revision: v.revision };
}

function parseEvent(v: unknown): FirewallEvent | undefined {
  const summary = v !== null && typeof v === "object" && (v as ObjectValue).summary === true;
  if (!object(v) || !line(v.at, 40) || Number.isNaN(Date.parse(v.at)) || !line(v.host, 253) || !line(v.address, 45) || !line(v.method, 16) || !requestText(v.path, 1100) || !count(v.status) || v.status > 599 || !flag(v.blocked) || !line(v.message, 450) || !line(v.id, 64)) return undefined;
  if (v.summary !== undefined && !flag(v.summary)) return undefined;
  if (summary ? v.rule_id !== 0 : !positive(v.rule_id)) return undefined;
  if (v.account_id !== undefined && !(text(v.account_id) && /^[a-f0-9]{32}$/.test(v.account_id))) return undefined;
  if (v.website !== undefined && !line(v.website, 253)) return undefined;
  if (!Array.isArray(v.rules) || v.rules.length > 20 || (v.rules.length === 0) !== summary) return undefined;
  const rules: FirewallRuleMatch[] = [];
  for (const r of v.rules as unknown[]) {
    if (!object(r) || !positive(r.id) || !line(r.message, 450) || (r.matched !== undefined && !requestText(r.matched, 600))) return undefined;
    rules.push({ id: r.id, message: r.message, ...(r.matched ? { matched: r.matched } : {}) });
  }
  return {
    at: v.at, host: v.host, address: v.address, method: v.method, path: v.path, status: v.status, blocked: v.blocked, rule_id: v.rule_id as number, message: v.message, rules, summary, id: v.id,
    ...(v.account_id ? { account_id: v.account_id } : {}), ...(v.website ? { website: v.website } : {}),
  };
}

export function parseFirewallEvents(v: unknown): FirewallEvents | undefined {
  if (!object(v) || !flag(v.more) || !Array.isArray(v.items) || v.items.length > 100) return undefined;
  const items = v.items.map(parseEvent);
  return items.includes(undefined) ? undefined : { items: items as FirewallEvent[], more: v.more };
}

// What a rule's message says, in the panel's words where the rule set's
// are hard to read; the rule set's own words stay under Technical details.
const plain: readonly [RegExp, string][] = [
  [/SQL Injection/i, "An attempt to read or change the website's database (SQL injection)"],
  [/XSS|Cross.?Site Scripting/i, "An attempt to run a script in visitors' browsers (cross-site scripting)"],
  [/Path Traversal|Directory Traversal/i, "An attempt to reach files outside the website (path traversal)"],
  [/Local File Inclusion|OS File Access|Restricted File Access/i, "An attempt to read a file the website does not serve"],
  [/Remote Command Execution|Unix Command|Windows Command|Shell/i, "An attempt to run a command on the server"],
  [/PHP/i, "An attempt to run PHP code sent with the request"],
  [/Remote File Inclusion/i, "An attempt to make the website load code from elsewhere"],
  [/Scanner|Security Scanner/i, "A tool that scans websites for weak spots"],
  [/Protocol|Request Header|Content-Type|Method is not allowed|Invalid/i, "A request that breaks the rules of HTTP"],
];

export function plainMessage(message: string): string {
  return plain.find(([pattern]) => pattern.test(message))?.[1] ?? message;
}

// ---- Errors and requests ----------------------------------------------------------

type Operation = "read" | "change" | "events";
const whatFailed: Record<Operation, string> = {
  read: "The firewall's setting could not be loaded.",
  change: "The firewall setting was not changed.",
  events: "The blocked requests could not be loaded.",
};
const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";

// message is what happened, why and next are shown under it, technical
// under "Technical details". customerNext is the step for a customer's own
// login where next names the server.
export class FirewallApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly customerNext: string | undefined;
  readonly field: string | undefined;
  constructor(status: number, what: string, why: string, next: string, technical: string, customerNext?: string, field?: string) {
    super(what);
    this.name = "FirewallApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext; this.field = field;
  }
}

function serverText(v: unknown, limit = 900): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

function explain(sent: boolean, status: number, detail: string): { why: string; next: string; customerNext?: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: detail || "That website was not found.", next: "Go back to Websites and choose it again." };
    case 409: return { why: detail || "The setting changed after the page read it.", next: "Look at the setting as it is now, then try again.", customerNext: "Look at the setting as it is now, then try again." };
    case 400: case 415: case 422: return { why: detail || "The server could not read the request.", next: detail ? "Correct it, then try again." : versions, customerNext: "Reload the page." };
    case 503: return { why: detail || "A part of the server that this needs is not available right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: "Try again in a minute." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: sent ? "Reload the page to see whether the change was made." : "Try again.", customerNext: "Try again." };
  }
}

async function request(operation: Operation, url: string, options: { body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal }): Promise<unknown> {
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
      const seconds = Math.round(options.timeoutMs / 1000);
      if (timedOut) throw new FirewallApiError(0, whatFailed[operation], `The server did not answer within ${seconds} seconds.`, sent ? "Reload the page to see whether the change was made." : "Try again.", `${where}: no answer within ${seconds} s`);
      throw new FirewallApiError(0, whatFailed[operation], options.signal?.aborted ? "The request was cancelled." : "The panel could not reach its server.", "Check that this computer is online, then try again.", `${where}: ${options.signal?.aborted ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : undefined;
      const field = first && text(first.location) && first.location.startsWith("body.") ? first.location.slice(5) : undefined;
      const note = first && !field ? serverText(first.message, 300) : "";
      const { why, next, customerNext } = explain(sent, response.status, serverText(problem.detail));
      throw new FirewallApiError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${note ? `; ${note}` : ""}`, customerNext, field);
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

const unexpected = (operation: Operation, where: string) => new FirewallApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", versions, `${where}: response did not match the firewall contract`, "Reload the page.");
const validAccountId = (v: string) => /^[a-f0-9]{32}$/.test(v);
const sitePath = (accountId: string) => `/api/v1/websites/sites/${accountId}/firewall`;
const noWebsite = (operation: Operation) => new FirewallApiError(404, whatFailed[operation], "This address does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");

async function csrfToken(signal?: AbortSignal): Promise<string> {
  const value = await request("change", "/api/v1/session", { timeoutMs: readTimeoutMs, signal });
  if (!validSession(value)) throw unexpected("change", "GET /api/v1/session");
  if (!value.authenticated) throw new FirewallApiError(401, whatFailed.change, "Your sign-in has ended.", "Sign in again, then try again.", "GET /api/v1/session: not signed in");
  return value.csrf_token;
}

async function read<T>(operation: Operation, url: string, parse: (v: unknown) => T | undefined, signal?: AbortSignal): Promise<T> {
  const value = parse(await request(operation, url, { timeoutMs: readTimeoutMs, signal }));
  if (!value) throw unexpected(operation, `GET ${url}`);
  return value;
}

export function getFirewall(options: { signal?: AbortSignal } = {}): Promise<Firewall> {
  return read("read", "/api/v1/websites/firewall", parseFirewall, options.signal);
}

// customersMayChange: left out, the server keeps it as it is.
export async function setFirewall(now: Pick<Firewall, "revision">, enabled: boolean, wanted: FirewallMode, options: { signal?: AbortSignal; customersMayChange?: boolean } = {}): Promise<Firewall> {
  const csrf = await csrfToken(options.signal);
  const body = { enabled, mode: wanted, ...(options.customersMayChange === undefined ? {} : { customers_may_change: options.customersMayChange }), expected_revision: now.revision };
  const value = parseFirewall(await request("change", "/api/v1/websites/firewall", { body, csrf, timeoutMs: changeTimeoutMs, signal: options.signal }));
  if (!value) throw unexpected("change", "POST /api/v1/websites/firewall");
  return value;
}

export function getFirewallEvents(options: { signal?: AbortSignal } = {}): Promise<FirewallEvents> {
  return read("events", "/api/v1/websites/firewall/events", parseFirewallEvents, options.signal);
}

export function getSiteFirewall(accountId: string, options: { signal?: AbortSignal } = {}): Promise<SiteFirewall> {
  if (!validAccountId(accountId)) return Promise.reject(noWebsite("read"));
  return read("read", sitePath(accountId), parseSiteFirewall, options.signal);
}

export async function setSiteFirewall(accountId: string, now: Pick<SiteFirewall, "revision">, change: { off: boolean; rules_off: number[]; wordpress?: boolean }, options: { signal?: AbortSignal } = {}): Promise<SiteFirewall> {
  if (!validAccountId(accountId)) throw noWebsite("change");
  const csrf = await csrfToken(options.signal);
  const value = parseSiteFirewall(await request("change", sitePath(accountId), { body: { ...change, expected_revision: now.revision }, csrf, timeoutMs: changeTimeoutMs, signal: options.signal }));
  if (!value) throw unexpected("change", `POST ${sitePath(accountId)}`);
  return value;
}

export function getSiteFirewallEvents(accountId: string, options: { signal?: AbortSignal } = {}): Promise<FirewallEvents> {
  if (!validAccountId(accountId)) return Promise.reject(noWebsite("events"));
  return read("events", `${sitePath(accountId)}/events`, parseFirewallEvents, options.signal);
}
