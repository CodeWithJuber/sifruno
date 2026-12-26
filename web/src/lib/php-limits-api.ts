import { checkValue, normalizeValue, phpSettingRules, rangeText, ruleOf, sizeKiB } from "./php-settings-api";
import type { PhpSettingName, PhpSettingRule } from "./php-settings-api";

// How far customers may change the PHP settings of their own websites (GET
// and POST /api/v1/websites/php-limits): on Settings an admin gives each of
// the six settings the highest value a customer may set, or leaves it empty
// and stays the only one who changes it. The checks here are the server's
// (internal/phplimits), so the form says what is wrong before it sends; the
// server stays the authority. No React.

export type PhpLimitValues = Record<PhpSettingName, string>;
export interface PhpLimits { values: PhpLimitValues; revision: number }

export const phpLimitsURL = "/api/v1/websites/php-limits";
export const readRoute = "GET /api/v1/websites/php-limits";
export const saveRoute = "POST /api/v1/websites/php-limits";

// The most memory any website can have (hostaccounts.MaxMemoryMiB). What one
// customer may set is never more than its own website's memory.
export const mostMemory = "65536M";

const fill = (value: (name: PhpSettingName) => string) => Object.fromEntries(phpSettingRules.map((rule) => [rule.name, value(rule.name)])) as PhpLimitValues;

export const emptyLimits: PhpLimitValues = fill(() => "");

// What a WordPress shop or a page builder asks for, and no more.
export const suggestedLimits: PhpLimitValues = { memory_limit: "512M", upload_max_filesize: "256M", post_max_size: "256M", max_execution_time: "300", max_input_time: "300", max_input_vars: "10000" };

export const normalizeLimits = (values: PhpLimitValues): PhpLimitValues => fill((name) => normalizeValue(ruleOf(name), values[name]));
export const sameLimits = (a: PhpLimitValues, b: PhpLimitValues) => phpSettingRules.every((rule) => a[rule.name] === b[rule.name]);
export const hasLimits = (values: PhpLimitValues) => phpSettingRules.some((rule) => values[rule.name] !== "");

// The values a limit can have, in words. A limit is for every website, so
// memory_limit's most is not one website's memory.
export const limitRange = (rule: PhpSettingRule): string => rule.name === "memory_limit" ? `32M to ${mostMemory}` : rangeText(rule, "");

// Why each wrong value is wrong.
export function limitProblems(values: PhpLimitValues): Partial<PhpLimitValues> {
  const problems: Partial<PhpLimitValues> = {};
  for (const rule of phpSettingRules) {
    const why = checkValue(rule, values[rule.name], mostMemory);
    if (why) problems[rule.name] = why.replace(" (this website's memory)", "");
  }
  const upload = values.upload_max_filesize.trim();
  const post = values.post_max_size.trim();
  if (upload && post && !problems.upload_max_filesize && !problems.post_max_size && (sizeKiB(post) ?? 0) < (sizeKiB(upload) ?? 0)) {
    problems.post_max_size = `Largest form post must be at least the largest upload (${upload.toUpperCase()}): an upload travels inside a form post.`;
  }
  return problems;
}

// What a save did, for the line beside the button.
export function savedLimits(values: PhpLimitValues): string {
  const open = phpSettingRules.filter((rule) => values[rule.name] !== "").length;
  if (open === 0) return "Saved. Only you can change PHP settings.";
  return open === phpSettingRules.length ? "Saved. Customers can change all six settings, up to these limits." : `Saved. Customers can change ${open} of the six settings, up to these limits.`;
}

// ---- Reading the server's answer ----------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";

export function parsePhpLimits(v: unknown): PhpLimits | undefined {
  if (!object(v) || !Number.isSafeInteger(v.revision) || (v.revision as number) < 0) return undefined;
  if (!phpSettingRules.every((rule) => text(v[rule.name]))) return undefined;
  const values = fill((name) => v[name] as string);
  return Object.keys(limitProblems(values)).length === 0 ? { values, revision: v.revision as number } : undefined;
}

// ---- Errors -------------------------------------------------------------------

export type Operation = "read" | "save";
export const whatFailed: Record<Operation, string> = {
  read: "What customers may change could not be loaded.",
  save: "What customers may change was not saved.",
};

export class PhpLimitsError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly field?: PhpSettingName;
  readonly stale: boolean;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: PhpSettingName) {
    super(what);
    this.name = "PhpLimitsError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = status === 409;
    if (field) this.field = field;
  }
}

const serverText = (v: unknown, limit: number): string => text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";

function explain(operation: Operation, status: number, detail: string): { why: string; next: string } {
  const save = operation === "save";
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: save ? "Sign in again, then save again." : "Sign in again." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in as an admin if asked, and try again." };
    case 409: return { why: "Someone saved these limits after this page loaded them, so nothing was changed.", next: "Load what is saved now, check it, then make your change again." };
    case 413: case 422: return { why: detail || "The server did not accept these values.", next: "Correct the value it names, then save again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return { why: detail || "The panel cannot keep these limits right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno service log." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

function fieldFrom(location: unknown): PhpSettingName | undefined {
  const name = text(location) ? location.replace(/^body\./, "") : "";
  return phpSettingRules.find((rule) => rule.name === name)?.name;
}

// ---- Requests -----------------------------------------------------------------

export const timeoutMs = 20000;

async function request(operation: Operation, options: { method: "GET" | "POST"; body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<PhpLimits> {
  const where = `${options.method} ${phpLimitsURL}`;
  const sent = options.method === "POST";
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(phpLimitsURL, {
        method: options.method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const what = sent ? "The panel could not confirm that the limits were saved." : whatFailed[operation];
      const next = sent ? "Reload the page to see what is saved." : "Check that Sifruno is running and this computer is online, then try again.";
      const seconds = Math.round(timeoutMs / 1000);
      if (timedOut) throw new PhpLimitsError(0, what, `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new PhpLimitsError(0, what, cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
      const technical = serverText(first.message, 600);
      const { why, next } = explain(operation, response.status, serverText(problem.detail, 900));
      throw new PhpLimitsError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${technical ? `; ${technical}` : ""}`, response.status === 422 ? fieldFrom(first.location) : undefined);
    }
    const limits = parsePhpLimits(value);
    if (!limits) throw new PhpLimitsError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the PHP limits contract`);
    return limits;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

export const getPhpLimits = (options: { signal?: AbortSignal } = {}) => request("read", { method: "GET", signal: options.signal });

// Saves the values over expectedRevision. Nothing is sent when a value
// fails the checks or there is no CSRF value.
export async function savePhpLimits(values: PhpLimitValues, expectedRevision: number, csrf: string, options: { signal?: AbortSignal } = {}): Promise<PhpLimits> {
  const body = normalizeLimits(values);
  const problems = limitProblems(body);
  const field = phpSettingRules.find((rule) => problems[rule.name])?.name;
  if (field) throw new PhpLimitsError(422, whatFailed.save, problems[field] ?? "", "Correct it, then save again.", "not sent: a value failed the panel's check", field);
  if (!csrf) throw new PhpLimitsError(401, whatFailed.save, "Your sign-in has ended.", "Sign in again, then save again.", "not sent: no session");
  return request("save", { method: "POST", body: { ...body, expected_revision: expectedRevision }, csrf, signal: options.signal });
}
