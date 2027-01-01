import { validSession } from "./sites-api";
import { diskSpeedSummary, limitsSummary, validAccountId } from "./websites-api";
import type { WebsiteDetail, WebsiteLimits } from "./websites-api";

// A website's limits as the admin changes them on its Settings: the form's
// fields in plain units (processes, GB of memory, CPUs, disk speed), what they mean in
// words, and the request that sets them. The limits belong to the website's
// hosting account; POST /api/v1/accounts/{id}/plan sets them together with
// the account's plan name, which this form reads and sends back unchanged.
//
// What the server takes (internal/hostaccounts/types.go validPlan,
// limits.go validLimits, internal/api/accounts.go prepareAccountJSON):
// plan, 1 to 64 bytes with no leading or trailing space or control
// character; limits with processes, memory_mib and cpu_percent and, if given,
// io_mib_per_second and iops, each a whole number in its bounds;
// expected_revision, the account's revision
// (a website's revision is its account's); reason, 1 to 500 bytes, likewise
// untrimmed text. It answers the hosting account.

// The Limits section's address on the Settings page (#limits), which the
// Overview's Limits line links to.
export const limitsAnchor = "limits";

export const defaultLimits: WebsiteLimits = { processes: 100, memory_mib: 1024, cpu_percent: 100, io_mib_per_second: 50, iops: 2000 };
export const limitBounds = {
  processes: { min: 32, max: 4096 },
  memory_mib: { min: 256, max: 65536 },
  cpu_percent: { min: 10, max: 6400 },
  io_mib_per_second: { min: 1, max: 10240 },
  iops: { min: 100, max: 1000000 },
} as const;

// Whether the server limits disk speed. One that does not leaves it out of
// the website's limits; the form then has no fields for it and sends none.
export const hasDiskSpeed = (limits: WebsiteLimits | undefined): boolean => limits?.io_mib_per_second !== undefined && limits.iops !== undefined;

// The defaults for a website with these limits: with disk speed only when
// its server knows it.
export function defaultsFor(limits: WebsiteLimits | undefined): WebsiteLimits {
  const { processes, memory_mib, cpu_percent } = defaultLimits;
  return hasDiskSpeed(limits) ? defaultLimits : { processes, memory_mib, cpu_percent };
}

export function defaultsSentence(limits: WebsiteLimits | undefined): string {
  return hasDiskSpeed(limits)
    ? "The defaults are 100 processes, 1 GB of memory, 1 CPU, and 50 MB and 2000 operations a second of disk speed."
    : "The defaults are 100 processes, 1 GB of memory and 1 CPU.";
}

// ---- What the section shows ------------------------------------------------

// The limits in limitsSummary's words, and the disk speed when there is one.
const inWords = (limits: WebsiteLimits) => [`${limitsSummary(limits)} at one time.`, diskSpeedSummary(limits)].filter(Boolean).join(" ");

// The state line: the limits in force.
export function limitsInForce(limits: WebsiteLimits | undefined): string {
  return limits ? inWords(limits) : "Not reported by the server.";
}

// Whether the limits can change now, by what the server refuses. A plan
// change of a suspended website is allowed (setPlan has no state check). A
// partly deleted website has no hosting account (404); an account that needs
// a check holds an unfinished change, and the server refuses every change
// while one is unfinished (store.go mutationReady).
export type LimitsChange = { kind: "ready" } | { kind: "blocked"; why: string };

export function limitsChange(site: Pick<WebsiteDetail, "state">): LimitsChange {
  if (site.state === "partly_deleted") return { kind: "blocked", why: "The hosting account is already deleted, so its limits cannot change." };
  if (site.state !== "active" && site.state !== "suspended") return { kind: "blocked", why: "The limits cannot change until the hosting account has been checked." };
  return { kind: "ready" };
}

// What saving does to the running website, said before it is sent. The
// broker writes the new limits for the account's processes at once, and
// for a website with PHP rewrites the web server's settings, which restarts
// its PHP (limits.go applyPlanLimits, store.go setPlan).
export function limitsEffect(site: Pick<WebsiteDetail, "php_version">): string {
  return site.php_version
    ? "Saving applies the new limits at once to everything this website runs, and restarts its PHP so it uses them."
    : "Saving applies the new limits at once to everything this website runs.";
}

// ---- The form ---------------------------------------------------------------

export type LimitField = "processes" | "memory" | "cpu" | "speed" | "operations";
export interface LimitsDraft { processes: string; memory: string; cpu: string; speed?: string; operations?: string }

// Up to two decimals, without trailing zeros: 1.5, 0.25, 2.
function decimal(value: number): string {
  return String(Number(value.toFixed(2)));
}
export const memoryText = (mib: number) => decimal(mib / 1024);
export const cpuText = (percent: number) => decimal(percent / 100);

export function draftOf(limits: WebsiteLimits): LimitsDraft {
  return {
    processes: String(limits.processes), memory: memoryText(limits.memory_mib), cpu: cpuText(limits.cpu_percent),
    ...(hasDiskSpeed(limits) ? { speed: String(limits.io_mib_per_second), operations: String(limits.iops) } : {}),
  };
}

// A number as a person types it: digits with one decimal point or comma.
function amount(text: string): number | undefined {
  const value = text.trim().replace(",", ".");
  if (!/^(\d+(\.\d*)?|\.\d+)$/.test(value)) return undefined;
  const n = Number(value);
  return Number.isFinite(n) ? n : undefined;
}

export const fieldRange: Record<LimitField, string> = {
  processes: "Enter a whole number from 32 to 4096 processes.",
  memory: "Enter from 0.25 GB (256 MB) to 64 GB of memory.",
  cpu: "Enter from 0.1 to 64 CPUs.",
  speed: "Enter a whole number from 1 to 10240 MB a second.",
  operations: "Enter a whole number from 100 to 1000000 operations a second.",
};

// A whole number in its bounds, or undefined.
function whole(text: string | undefined, bounds: { min: number; max: number }): number | undefined {
  const n = amount(text ?? "");
  return n !== undefined && Number.isInteger(n) && n >= bounds.min && n <= bounds.max ? n : undefined;
}

// The draft as limits, field by field. A field whose text is still the one
// the form started with keeps its exact value, so 1000 MB shown as 0.98 GB
// is sent back as 1000, not rounded.
export function readDraft(draft: LimitsDraft, start: WebsiteLimits): { limits?: WebsiteLimits; errors: Partial<Record<LimitField, string>> } {
  const errors: Partial<Record<LimitField, string>> = {};
  const startDraft = draftOf(start);

  const processes = whole(draft.processes, limitBounds.processes);
  if (processes === undefined) errors.processes = fieldRange.processes;

  let memory: number | undefined;
  if (draft.memory.trim() === startDraft.memory) memory = start.memory_mib;
  else {
    const gb = amount(draft.memory);
    const mib = gb === undefined ? undefined : Math.round(gb * 1024);
    if (mib !== undefined && mib >= limitBounds.memory_mib.min && mib <= limitBounds.memory_mib.max) memory = mib;
  }
  if (memory === undefined) errors.memory = fieldRange.memory;

  let cpu: number | undefined;
  const cpus = amount(draft.cpu);
  const percent = cpus === undefined ? undefined : Math.round(cpus * 100);
  if (percent !== undefined && percent >= limitBounds.cpu_percent.min && percent <= limitBounds.cpu_percent.max) cpu = percent;
  else errors.cpu = fieldRange.cpu;

  let disk: Pick<WebsiteLimits, "io_mib_per_second" | "iops"> = {};
  if (hasDiskSpeed(start)) {
    disk = { io_mib_per_second: whole(draft.speed, limitBounds.io_mib_per_second), iops: whole(draft.operations, limitBounds.iops) };
    if (disk.io_mib_per_second === undefined) errors.speed = fieldRange.speed;
    if (disk.iops === undefined) errors.operations = fieldRange.operations;
  }

  if (processes === undefined || memory === undefined || cpu === undefined || Object.keys(errors).length > 0) return { errors };
  return { limits: { processes, memory_mib: memory, cpu_percent: cpu, ...disk }, errors };
}

export const sameLimits = (a: WebsiteLimits | undefined, b: WebsiteLimits | undefined) =>
  Boolean(a && b) && a!.processes === b!.processes && a!.memory_mib === b!.memory_mib && a!.cpu_percent === b!.cpu_percent &&
  a!.io_mib_per_second === b!.io_mib_per_second && a!.iops === b!.iops;

// The live result under the fields.
export function limitsPreview(limits: WebsiteLimits | undefined): string {
  return limits ? `This website may use: ${inWords(limits)}` : "Fix the marked fields to see what this website may use.";
}

// ---- The note and the reason ------------------------------------------------

// The server records a reason with every change. Left empty, this is sent.
export const defaultReason = "Limits changed on the website's Settings";
export const noteLimit = 500;

const bytes = (text: string) => new TextEncoder().encode(text).length;

// undefined when the note can be sent; otherwise what to fix.
export function noteProblem(note: string): string | undefined {
  const text = note.trim();
  if (/\p{Cc}/u.test(text)) return "Use letters, numbers and punctuation only.";
  if (bytes(text) > noteLimit) return `The note is too long: use at most ${noteLimit} bytes. Letters with accents or from other scripts take 2 to 4 bytes each.`;
  return undefined;
}

export function reasonOf(note: string): string {
  const text = note.trim();
  return text === "" ? defaultReason : text;
}

// ---- The plan name ----------------------------------------------------------

// The server's own check of a plan name (validText(plan, 64)).
export function validPlanName(v: unknown): v is string {
  return typeof v === "string" && v !== "" && v.trim() === v && bytes(v) <= 64 && !/\p{Cc}/u.test(v);
}

// The account's plan, read from GET /api/v1/accounts (admins only):
// "plan" is the plan name to send back, "missing" the account is not in the
// list, "unreadable" the list or the plan name is not one the panel can use.
export type AccountPlan = { kind: "plan"; plan: string; revision: number } | { kind: "missing" } | { kind: "unreadable"; detail: string };

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);

export function accountPlan(list: unknown, accountId: string): AccountPlan {
  if (!object(list) || !Array.isArray(list.items)) return { kind: "unreadable", detail: "the account list is not an object with items" };
  const account = list.items.find((item) => object(item) && item.id === accountId);
  if (!account) return { kind: "missing" };
  if (!validPlanName(account.plan)) return { kind: "unreadable", detail: "the account's plan name is missing or not 1 to 64 characters of plain text" };
  if (!Number.isSafeInteger(account.revision) || (account.revision as number) < 1) return { kind: "unreadable", detail: "the account's revision is not a positive whole number" };
  return { kind: "plan", plan: account.plan, revision: account.revision as number };
}

// ---- The request ------------------------------------------------------------

export interface PlanBody { plan: string; limits: WebsiteLimits; expected_revision: number; reason: string }

// Only the keys the server takes, and disk speed only when it is set.
const known = (l: WebsiteLimits): WebsiteLimits => ({
  processes: l.processes, memory_mib: l.memory_mib, cpu_percent: l.cpu_percent,
  ...(hasDiskSpeed(l) ? { io_mib_per_second: l.io_mib_per_second, iops: l.iops } : {}),
});

export function planBody(plan: string, limits: WebsiteLimits, revision: number, note: string): PlanBody {
  return {
    plan,
    limits: known(limits),
    expected_revision: revision,
    reason: reasonOf(note),
  };
}

const positive = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) > 0;
function inBounds(v: unknown): v is WebsiteLimits {
  return object(v) && positive(v.processes) && positive(v.memory_mib) && positive(v.cpu_percent) &&
    v.processes >= limitBounds.processes.min && v.processes <= limitBounds.processes.max &&
    v.memory_mib >= limitBounds.memory_mib.min && v.memory_mib <= limitBounds.memory_mib.max &&
    v.cpu_percent >= limitBounds.cpu_percent.min && v.cpu_percent <= limitBounds.cpu_percent.max &&
    (v.io_mib_per_second === undefined && v.iops === undefined ||
      positive(v.io_mib_per_second) && positive(v.iops) &&
      v.io_mib_per_second >= limitBounds.io_mib_per_second.min && v.io_mib_per_second <= limitBounds.io_mib_per_second.max &&
      v.iops >= limitBounds.iops.min && v.iops <= limitBounds.iops.max);
}

// The website after the change, from the server's answer (the hosting
// account): its new limits and revision. undefined when the answer does not
// give both for this account; the page then reads the website again.
export function siteAfter(site: WebsiteDetail, answer: unknown): WebsiteDetail | undefined {
  if (!object(answer) || answer.id !== site.account_id || !positive(answer.revision) || !inBounds(answer.limits)) return undefined;
  return { ...site, revision: answer.revision, limits: known(answer.limits) };
}

export function changedSentence(domain: string, limits: WebsiteLimits): string {
  return `The limits of ${domain} changed. It may now use: ${inWords(limits)}`;
}

// ---- Errors -----------------------------------------------------------------

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". problemFrom (websites/state.ts) reads these.
export class SiteLimitsError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  constructor(status: number, what: string, why: string, next: string, technical: string) {
    super(what);
    this.name = "SiteLimitsError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
  }
}

export type LimitsOperation = "plan" | "change";
const whatFailed: Record<LimitsOperation, string> = {
  plan: "The website's plan could not be read, so the limits cannot be changed yet.",
  change: "The limits were not changed.",
};
const reloadNext = "Reload this website to see the limits in force, then try again.";
const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";

// Why and the next step, by the HTTP status. The server's own words name its
// services ("broker"), so they go under Technical details, except a web
// server test that failed, which says what to do.
export function explainLimits(operation: LimitsOperation, status: number, detail = ""): { why: string; next: string } {
  const change = operation === "change";
  switch (status) {
    case 0: return change
      ? { why: "The panel could not confirm the change: the server did not answer.", next: reloadNext }
      : { why: "The panel could not reach its server.", next: "Check that Sifruno is running and this computer is online, then try again." };
    case 400: case 413: case 415: return { why: "The server could not read the request.", next: versions };
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: "This website's hosting account was not found. It may have been deleted.", next: "Go back to Websites and choose the website again. If it is not listed, it was removed." };
    case 409: return change
      ? { why: "The website changed after this page was loaded, or another change to it is still running.", next: reloadNext }
      : { why: "The hosting account changed while it was read.", next: "Try again." };
    case 422: return /web server's configuration test failed/.test(detail)
      ? { why: "The web server's settings test failed with these limits, so the server kept the old ones. Nothing changed.", next: "Try other limits, or check the web server's settings on this server." }
      : { why: "The server did not accept these limits.", next: "Check that each field is in its range, then try again. If it happens again, the panel and the server may be different versions." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return change
      ? { why: "The service that changes hosting accounts is not available, or a hosting account has a change it did not finish. The limits may not have changed.", next: `${reloadNext} If it keeps failing, check the Sifruno services on this server.` }
      : { why: "The service that reads hosting accounts is not available right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno services on this server." };
    default: return { why: `The server answered with an error (HTTP ${status}).`, next: change ? reloadNext : "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

// The problem when the plan was read but cannot be used.
export function planProblem(plan: Exclude<AccountPlan, { kind: "plan" }>): SiteLimitsError {
  return plan.kind === "missing"
    ? new SiteLimitsError(404, whatFailed.plan, "The server's list of hosting accounts does not include this website's account.", "Reload this website. If it is still missing, its hosting account may have been deleted.", "GET /api/v1/accounts: no item with this website's account id")
    : new SiteLimitsError(0, whatFailed.plan, "The server's answer does not hold a plan name the panel can send back unchanged, and the panel does not guess one.", versions, `GET /api/v1/accounts: ${plan.detail}`);
}

const text = (v: unknown): v is string => typeof v === "string";
const serverText = (v: unknown, limit = 500) => text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";

const readTimeoutMs = 10000;
// The server gives an account change 60 seconds to answer (api.go).
const changeTimeoutMs = 65000;

async function request(operation: LimitsOperation, url: string, options: { method?: "GET" | "POST"; body?: unknown; csrf?: string; signal?: AbortSignal; timeoutMs: number; note?: string }): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const note = options.note ? `; ${options.note}` : "";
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
      const { why, next } = explainLimits(operation, 0);
      const seconds = Math.round(options.timeoutMs / 1000);
      const late = operation === "change" ? `The server did not answer within ${seconds} seconds, so the panel cannot tell whether the limits changed.` : `The server did not answer within ${seconds} seconds.`;
      throw new SiteLimitsError(0, whatFailed[operation], timedOut ? late : why, next,
        `${where}: ${timedOut ? `no answer within ${Math.round(options.timeoutMs / 1000)} s` : options.signal?.aborted ? "cancelled" : "network error"}${note}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      const detail = serverText(problem.detail, 900);
      const { why, next } = explainLimits(operation, response.status, detail);
      throw new SiteLimitsError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${detail ? `: ${detail}` : ""}${note}`);
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

// The plan name to send back, from the account list.
export async function readAccountPlan(accountId: string, options: { signal?: AbortSignal } = {}): Promise<{ plan: string; revision: number }> {
  const plan = accountPlan(await request("plan", "/api/v1/accounts", { timeoutMs: readTimeoutMs, signal: options.signal }), accountId);
  if (plan.kind !== "plan") throw planProblem(plan);
  return { plan: plan.plan, revision: plan.revision };
}

// Sets the website's limits, with its plan name unchanged. Resolves to the
// website as it now is, or undefined when the answer did not say (the
// change was made; read the website again).
export async function changeSiteLimits(site: WebsiteDetail, plan: string, limits: WebsiteLimits, note: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteDetail | undefined> {
  const nothingSent = (why: string, technical: string) => new SiteLimitsError(0, whatFailed.change, why, versions, `${technical}; nothing was sent`);
  if (!validAccountId(site.account_id)) throw nothingSent("This page does not point to a website.", "account id is not 32 lowercase hex characters");
  if (!validPlanName(plan)) throw nothingSent("The plan name the panel read cannot be sent back.", "plan name is not 1 to 64 characters of plain text");
  if (!inBounds(limits)) throw nothingSent("A limit is outside its range.", "limits outside the server's bounds");
  if (noteProblem(note)) throw nothingSent(noteProblem(note)!, "note is not plain text of at most 500 bytes");
  let session: unknown;
  try {
    session = await request("change", "/api/v1/session", { timeoutMs: readTimeoutMs, signal: options.signal });
  } catch (error) {
    if (error instanceof SiteLimitsError) throw new SiteLimitsError(error.status, error.message, error.status === 0 ? "The panel could not reach its server, so nothing was sent." : error.why, error.status === 0 ? "Check that Sifruno is running, then try again." : error.next, `${error.technical}; nothing was sent`);
    throw error;
  }
  if (!validSession(session) || !session.authenticated) throw new SiteLimitsError(401, whatFailed.change, "Your sign-in has ended.", "Sign in again, then try again.", "GET /api/v1/session: not signed in; nothing was sent");
  const url = `/api/v1/accounts/${site.account_id}/plan`;
  const answer = await request("change", url, { method: "POST", body: planBody(plan, limits, site.revision, note), csrf: session.csrf_token, timeoutMs: changeTimeoutMs, signal: options.signal, note: `expected revision ${site.revision}` });
  return siteAfter(site, answer);
}
