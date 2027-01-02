// The host's named plans (internal/api/plans.go): an admin makes them under
// Customers, Plans, and puts websites on them. The checks here mirror the
// server's (internal/plans); the server stays the authority. Pure pieces and
// the requests; no React.

import { defaultLimits, limitBounds, readDraft, draftOf } from "./site-limits";
import type { LimitField, LimitsDraft } from "./site-limits";
import { noPlanCounts, planCounts, planCountsSentence, planCountText, maxPlanCount, maxPlanTraffic, readPlanCount } from "./plan-counts";
import type { PlanCount, PlanCounts } from "./plan-counts";
import { actionTimeoutMs, diskSpeedSummary, limitsSummary, parseWebsiteDetail, validAccountId } from "./websites-api";
import type { WebsiteDetail } from "./websites-api";

export interface PlanLimits { disk_mib: number; processes: number; memory_mib: number; cpu_percent: number; io_mib_per_second: number; iops: number }
// same: the website has the plan's limits. earlier: it differs only by what
// the plan was before. own: a limit was changed on the website itself.
export type Standing = "same" | "earlier" | "own";
export interface PlanWebsite { account_id: string; domain: string; state: string; revision: number; standing: Standing; limits: PlanLimits }
// tools_off: what the customers of its websites cannot use, by planTools' ids.
// The max_ numbers: how many of a thing they can have; 0 names no number.
export interface Plan extends PlanCounts { id: string; name: string; limits: PlanLimits; tools_off: string[]; websites: PlanWebsite[]; other_accounts: string[] }
export interface PlanList { revision: number; plans: Plan[]; websites_known: boolean }

export const plansURL = "/api/v1/websites/plans";
export const readPlansRoute = "GET /api/v1/websites/plans";
export const changePlansRoute = "POST /api/v1/websites/plans";
export const setPlanRoute = "POST /api/v1/websites/sites/{account_id}/plan";

export const diskBounds = { min: 1024, max: 1 << 20 };
export const newPlanLimits: PlanLimits = { disk_mib: 5120, processes: defaultLimits.processes, memory_mib: defaultLimits.memory_mib, cpu_percent: defaultLimits.cpu_percent, io_mib_per_second: defaultLimits.io_mib_per_second!, iops: defaultLimits.iops! };

// ---- Words ------------------------------------------------------------------

const decimal = (value: number) => String(Number(value.toFixed(2)));
export const diskWords = (mib: number) => mib >= 1024 ? `${decimal(mib / 1024)} GB of disk` : `${mib} MB of disk`;

// "5 GB of disk. Up to 100 processes, 1 GB of memory and 1 CPU." and the
// disk speed when there is one.
export function planSummary(limits: PlanLimits): string {
  const speed = limits.io_mib_per_second && limits.iops ? diskSpeedSummary(limits) : "";
  return [`${diskWords(limits.disk_mib)}.`, `${limitsSummary(limits)} at one time.`, speed].filter(Boolean).join(" ");
}

export const standingWords: Record<Standing, string> = {
  same: "Has the plan's limits",
  earlier: "Still has the plan's old limits",
  own: "Limits changed on the website itself",
};

// What a plan can leave out for the customers of its websites, in the order
// the form lists them (Tools in internal/plans). What is set up already keeps
// working: a tool taken off closes its page, for a customer and a reseller.
export const planTools: readonly { id: string; label: string; detail?: string }[] = [
  { id: "files", label: "Files and SFTP", detail: "The file manager and the SFTP keys." },
  { id: "git", label: "Deploy from Git" },
  { id: "backups", label: "Backups", detail: "Restoring and downloading them. Backups are made either way." },
  { id: "domains", label: "More domains, redirects and protection", detail: "Adding and removing them. Protection is folders with a password, and blocked addresses." },
  { id: "dns", label: "DNS records" },
  { id: "email", label: "Email" },
  { id: "databases", label: "Databases", detail: "An open phpMyAdmin stays open for up to an hour." },
  { id: "cron", label: "Cron jobs" },
  { id: "logs", label: "Logs" },
  { id: "wordpress", label: "WordPress admin sign-in", detail: "One press, without the WordPress password. The password works either way." },
  { id: "wordpress_updates", label: "WordPress updates", detail: "Checking for them and installing them, after a backup. WordPress's own admin pages can update either way." },
];

// "Not included: Deploy from Git, Cron jobs." and "" when nothing is left
// out. A tool this panel does not know keeps the server's word for it. lead:
// where the reader, an admin, has the tools all the same.
export function leftOutSentence(toolsOff: readonly string[] | undefined, lead = "Not included"): string {
  if (!toolsOff?.length) return "";
  const known = planTools.filter((tool) => toolsOff.includes(tool.id)).map((tool) => tool.label);
  return `${lead}: ${[...known, ...toolsOff.filter((id) => !planTools.some((tool) => tool.id === id))].join(", ")}.`;
}

// A plan where it is chosen: its limits, how many of a thing its customers
// can have, then what it leaves out.
export const planWords = (plan: Pick<Plan, "limits" | "tools_off" | PlanCount>): string => [planSummary(plan.limits), planCountsSentence(plan, plan.tools_off), leftOutSentence(plan.tools_off)].filter(Boolean).join(" ");

const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;
export const websitesCount = (n: number) => count(n, "website");

// The websites of a plan that do not have its limits: those with the old
// ones are offered; those changed by hand are named and left unless ticked.
export function differing(plan: Plan): { earlier: PlanWebsite[]; own: PlanWebsite[] } {
  return { earlier: plan.websites.filter((w) => w.standing === "earlier"), own: plan.websites.filter((w) => w.standing === "own") };
}

export function differenceSentence(plan: Plan): string {
  const { earlier, own } = differing(plan);
  return [
    earlier.length ? `${websitesCount(earlier.length)} still ${earlier.length === 1 ? "has" : "have"} the old limits.` : "",
    own.length ? `${websitesCount(own.length)} ${own.length === 1 ? "has" : "have"} limits changed on the website itself.` : "",
  ].filter(Boolean).join(" ");
}

// The plan a form for a new website may go on holding: the chosen one while
// the plans are being read and when it is still one of them, else none. A
// draft can hold a plan that was deleted since, or that cannot be shown
// because the plans could not be read; neither may be sent unseen.
export function keptPlan(value: string, plans: readonly Plan[] | undefined, failed: boolean): string {
  return (plans ? plans.some((p) => p.id === value) : !failed) ? value : "";
}

// What a failed request says about the websites after it. unsure: nobody
// knows whether this website was changed, since the answer was lost or the
// server could not tell. halt: why the rest would meet the same wall, or "".
// Every 503 that does not say that nothing changed is unsure: looking again
// is harmless, a wrong "was not changed" is not.
const beforeChange = /nothing changed|cannot show the websites|refuses to list the websites|are not set up on this server/i;
export function planFailure(error: unknown): { unsure: boolean; halt: string } {
  const e = error instanceof PlanError ? error : undefined;
  if (!e) return { unsure: false, halt: "" };
  if (e.status === 401) return { unsure: false, halt: "your sign-in ended" };
  if ((e.status === 0 && e.message === notKnown.put) || e.status === 502 || e.status === 504 || (e.status === 503 && !beforeChange.test(e.why))) return { unsure: true, halt: "the panel could not tell whether the change before it was made" };
  return { unsure: false, halt: e.status === 503 ? "the server cannot change websites right now" : "" };
}

// Puts the websites on a plan one after another; closed in the middle, each
// is either changed or not. stopped is asked before each: from then on none
// is sent. A failure the next website would meet too ends the run as well.
// It resolves to how many were changed, how many nobody knows about, how
// many were not tried, and why, when it was not the person who stopped it.
export type Applied = { state: "working" | "done" | "skipped" } | { state: "failed"; error: unknown };
export interface PlanRun { done: number; unsure: number; untried: number; halted: string }
export async function applyPlan<T extends { account_id: string }>(websites: readonly T[], put: (website: T) => Promise<unknown>, stopped: () => boolean, set: (accountId: string, outcome: Applied) => void, failureOf = planFailure): Promise<PlanRun> {
  const run: PlanRun = { done: 0, unsure: 0, untried: 0, halted: "" };
  for (const website of websites) {
    if (run.halted || stopped()) {
      run.untried += 1;
      set(website.account_id, { state: "skipped" });
      continue;
    }
    set(website.account_id, { state: "working" });
    try {
      await put(website);
      run.done += 1;
      set(website.account_id, { state: "done" });
    } catch (error) {
      const { unsure, halt } = failureOf(error);
      if (unsure) run.unsure += 1;
      run.halted = halt;
      set(website.account_id, { state: "failed", error });
    }
  }
  return run;
}

// What a run leaves open, after the sentence that says how many changed.
export function planRunRest(run: PlanRun): string {
  return [
    run.unsure ? `It is not known whether ${run.unsure === 1 ? "1 was" : `${run.unsure} were`} changed.` : "",
    run.untried ? `${run.untried === 1 ? "1 was" : `${run.untried} were`} not tried because ${run.halted || "you stopped"}.` : "",
  ].filter(Boolean).join(" ");
}

// ---- The form ---------------------------------------------------------------

export type PlanField = "name" | "disk" | LimitField | keyof PlanCounts;
export interface PlanDraft extends LimitsDraft, Record<keyof PlanCounts, string> { name: string; disk: string }

export const planDraft = (name: string, limits: PlanLimits, counts: PlanCounts = noPlanCounts): PlanDraft => ({
  name, disk: decimal(limits.disk_mib / 1024), ...draftOf(limits), speed: String(limits.io_mib_per_second), operations: String(limits.iops),
  max_mailboxes: planCountText(counts.max_mailboxes), max_databases: planCountText(counts.max_databases), max_domains: planCountText(counts.max_domains), traffic_gib: planCountText(counts.traffic_gib),
});

// What a plan's form starts from, read once when it opens. The revision goes
// with the values: sent together, a save made from an older list is refused
// instead of undoing another admin's change.
export interface PlanFormStart { name: string; limits: PlanLimits; counts: PlanCounts; toolsOff: readonly string[]; revision: number }
const countsOf = ({ max_mailboxes, max_databases, max_domains, traffic_gib }: PlanCounts): PlanCounts => ({ max_mailboxes, max_databases, max_domains, traffic_gib });
export const planFormStart = (list: PlanList, plan?: Plan): PlanFormStart => ({ name: plan?.name ?? "", limits: plan?.limits ?? newPlanLimits, counts: countsOf(plan ?? noPlanCounts), toolsOff: plan?.tools_off ?? [], revision: list.revision });

const bytes = (text: string) => new TextEncoder().encode(text).length;

export function planNameProblem(name: string): string | undefined {
  const text = name.trim();
  if (!text) return "Give the plan a name.";
  if (/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(text)) return "Use letters, numbers and punctuation only.";
  if (bytes(text) > 64) return "The name is too long: use at most 64 bytes. Letters with accents or from other scripts take 2 to 4 bytes each.";
  if (/^(default|custom)$/i.test(text) || /^[0-9a-f]{32}$/i.test(text)) return "This name has a meaning of its own on the server. Choose another.";
  return undefined;
}

export function readPlanDraft(draft: PlanDraft, start: PlanLimits): { name: string; limits?: PlanLimits; counts?: PlanCounts; errors: Partial<Record<PlanField, string>> } {
  const errors: Partial<Record<PlanField, string>> = {};
  const name = draft.name.trim();
  const nameError = planNameProblem(draft.name);
  if (nameError) errors.name = nameError;
  let disk: number | undefined;
  const text = draft.disk.trim().replace(",", ".");
  if (text === planDraft("", start).disk) disk = start.disk_mib;
  else if (/^(\d+(\.\d*)?|\.\d+)$/.test(text)) disk = Math.round(Number(text) * 1024);
  if (disk === undefined || disk < diskBounds.min || disk > diskBounds.max) errors.disk = "Enter from 1 GB to 1024 GB of disk.";
  const read = readDraft(draft, start);
  Object.assign(errors, read.errors);
  const counts = { ...noPlanCounts };
  for (const { id, label, tool } of planCounts) {
    const n = readPlanCount(draft[id]);
    if (n === undefined) errors[id] = `Enter a whole number from 1 to ${maxPlanCount}, or leave it empty. For none at all, untick “${planTools.find((t) => t.id === tool)?.label ?? label}” below.`;
    else counts[id] = n;
  }
  const traffic = readPlanCount(draft.traffic_gib, maxPlanTraffic);
  if (traffic === undefined) errors.traffic_gib = `Enter a whole number of GB from 1 to ${maxPlanTraffic.toLocaleString("en")}, or leave it empty.`;
  else counts.traffic_gib = traffic;
  if (!read.limits || disk === undefined || Object.keys(errors).length > 0) return { name, errors };
  const { processes, memory_mib, cpu_percent, io_mib_per_second = 0, iops = 0 } = read.limits;
  return { name, errors, counts, limits: { disk_mib: disk, processes, memory_mib, cpu_percent, io_mib_per_second, iops } };
}

export { limitBounds };

// ---- Reading the server's answers -------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const whole = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const standings: readonly string[] = ["same", "earlier", "own"];

function parseLimits(v: unknown): PlanLimits | undefined {
  if (!object(v)) return undefined;
  const keys = ["disk_mib", "processes", "memory_mib", "cpu_percent", "io_mib_per_second", "iops"] as const;
  if (!keys.every((key) => whole(v[key]))) return undefined;
  return Object.fromEntries(keys.map((key) => [key, v[key]])) as unknown as PlanLimits;
}

function parsePlanWebsite(v: unknown): PlanWebsite | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !text(v.domain) || !text(v.state) || !whole(v.revision) || !text(v.standing) || !standings.includes(v.standing)) return undefined;
  const limits = parseLimits(v.limits);
  return limits && { account_id: v.account_id, domain: v.domain, state: v.state, revision: v.revision, standing: v.standing as Standing, limits };
}

export function parsePlanList(v: unknown): PlanList | undefined {
  if (!object(v) || !whole(v.revision) || typeof v.websites_known !== "boolean" || !Array.isArray(v.plans) || v.plans.length > 50) return undefined;
  const plans: Plan[] = [];
  for (const p of v.plans) {
    if (!object(p) || !text(p.id) || !/^[0-9a-f]{32}$/.test(p.id) || !text(p.name) || !p.name || !Array.isArray(p.websites) || !Array.isArray(p.other_accounts) || !p.other_accounts.every(text)) return undefined;
    if (!Array.isArray(p.tools_off) || !p.tools_off.every(text)) return undefined;
    if (!whole(p.max_mailboxes) || !whole(p.max_databases) || !whole(p.max_domains) || !whole(p.traffic_gib)) return undefined;
    const limits = parseLimits(p.limits);
    const websites = p.websites.map(parsePlanWebsite);
    if (!limits || websites.some((w) => !w)) return undefined;
    plans.push({ id: p.id, name: p.name, limits, tools_off: p.tools_off, max_mailboxes: p.max_mailboxes, max_databases: p.max_databases, max_domains: p.max_domains, traffic_gib: p.traffic_gib, websites: websites as PlanWebsite[], other_accounts: p.other_accounts as string[] });
  }
  return { revision: v.revision, plans, websites_known: v.websites_known };
}

// ---- Errors -----------------------------------------------------------------

export type PlanOperation = "read" | "save" | "delete" | "put";
export const planFailed: Record<PlanOperation, string> = {
  read: "The plans could not be loaded",
  save: "The plan was not saved",
  delete: "The plan was not deleted",
  put: "The website's plan was not changed",
};
const notKnown: Record<PlanOperation, string> = {
  read: planFailed.read,
  save: "It is not known whether the plan was saved",
  delete: "It is not known whether the plan was deleted",
  put: "It is not known whether the website's plan was changed",
};

export class PlanError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  constructor(status: number, what: string, why: string, next: string, technical: string) {
    super(what);
    this.name = "PlanError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
  }
}

const serverText = (v: unknown) => text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, 900) : "";

// The server's sentence says what happened, why and what to do; next only
// adds where one is missing.
function explain(status: number, detail: string): { why: string; next: string } {
  if (status === 401) return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
  if (status === 429) return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
  if (detail) return { why: detail, next: "" };
  return { why: `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
}

// Saving or deleting a plan writes one file. Putting a website on a plan can
// change its disk limit and rewrite its web server settings, which restarts
// its PHP: that waits as long as every other change of a website, past the
// time the server allows it.
export const planTimeoutMs = 150000;
export const planReadTimeoutMs = 20000;

async function request(operation: PlanOperation, url: string, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<unknown> {
  const wait = operation === "read" ? planReadTimeoutMs : operation === "put" ? actionTimeoutMs : planTimeoutMs;
  const method = options.body === undefined ? "GET" : "POST";
  const where = `${method} ${url}`;
  const unknown = (why: string, technical: string) => new PlanError(0, method === "POST" ? notKnown[operation] : planFailed[operation], why,
    method === "POST" ? "Reload the page to see what is saved." : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${technical}`);
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, wait);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(method === "POST" ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(method === "POST" ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      throw unknown(timedOut ? "The server did not answer in time." : "The panel lost its connection to the server before it answered.", timedOut ? "no answer in time" : "network error");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const { why, next } = explain(response.status, serverText(problem.detail));
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? serverText(problem.errors[0].message) : "";
      // A failure on the way can come after the disk limit changed.
      const what = operation === "put" && response.status >= 500 ? "The change of the website's plan did not finish" : planFailed[operation];
      throw new PlanError(response.status, what, why, next, `${where} returned HTTP ${response.status}${first ? `; ${first}` : ""}`);
    }
    if (value === undefined) throw unknown("The server's answer could not be read.", "the answer was not JSON");
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

async function list(operation: PlanOperation, url: string, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<PlanList> {
  const out = parsePlanList(await request(operation, url, options));
  if (!out) throw new PlanError(0, planFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${url}: response did not match the plan list contract`);
  return out;
}

function needCSRF(operation: PlanOperation, csrf: string) {
  if (!csrf) throw new PlanError(401, planFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
}

export const getPlans = (options: { signal?: AbortSignal } = {}) => list("read", plansURL, options);

// Creates a plan, or with an id changes it. revision is the list's.
export async function savePlan(id: string | undefined, name: string, limits: PlanLimits, counts: PlanCounts, toolsOff: readonly string[], revision: number, csrf: string): Promise<PlanList> {
  needCSRF("save", csrf);
  return list("save", id ? `${plansURL}/${id}` : plansURL, { body: { name, ...limits, ...counts, tools_off: toolsOff, expected_revision: revision }, csrf });
}

export async function deletePlan(id: string, revision: number, csrf: string): Promise<PlanList> {
  needCSRF("delete", csrf);
  return list("delete", `${plansURL}/${id}/delete`, { body: { expected_revision: revision }, csrf });
}

// Puts one website on a plan ("" takes the plan off and leaves its limits).
// plansRevision, when given, refuses the change if the plans changed since.
export async function setWebsitePlan(accountId: string, plan: string, revision: number, csrf: string, plansRevision?: number): Promise<WebsiteDetail> {
  needCSRF("put", csrf);
  const url = `/api/v1/websites/sites/${accountId}/plan`;
  const value = await request("put", url, { body: { plan, expected_revision: revision, ...(plansRevision ? { expected_plans_revision: plansRevision } : {}) }, csrf });
  const site = parseWebsiteDetail(value);
  if (!site || site.account_id !== accountId) throw new PlanError(0, notKnown.put, "The server's answer was not in the form the panel expects.", "Reload the page to see what is saved.", `${url}: response did not match the website contract`);
  return site;
}
