import type { Say } from "@/lib/i18n";
import { formatBytes, formatDuration } from "./format";
import { validSession } from "./sites-api";
import { parseWebsiteUsage, validAccountId } from "./websites-api";
import type { WebsiteUsage } from "./websites-api";

// Client for a website's cron jobs, logs and usage. The server asks the
// hosting account service, which writes the account's crontab and reads the
// website's logs and quota; the jobs run as the website's own user.

export interface CronJob { schedule: string; command: string }
// next_run: RFC 3339 on the server's clock, or empty when the schedule names
// no date that comes (31 February).
// running_since and last_run are what the website's own record says of its
// runs; without either, how the job last ended is not known yet.
export interface CronEntry extends CronJob { id?: string; next_run: string; running_since?: string; last_run?: CronRun }
// How one run ended. stopped: ended before it could say, such as by a restart
// of the server; it has no end and no code. output is the end of what a
// failed run printed: shown as text, never as markup.
export interface CronRun { result: "worked" | "failed" | "stopped"; started: string; ended?: string; exit_code: number; output?: string }
export interface WebsiteCron {
  jobs: CronEntry[];
  max_jobs: number;
  // The server's clock, RFC 3339 with its UTC offset: schedules run on it.
  server_time: string;
  // The hosting account's revision; a change sends it back.
  revision: number;
  state: string;
  // false: the installed jobs keep no record of how they end (an update came
  // after they were saved, or they were changed outside the panel).
  recorded: boolean;
  // The server could not write the file that keeps how jobs end, so saving
  // them again may not help either.
  record_fault?: true;
}
export type LogKind = "access" | "error";
// lines hold what visitors sent: they are shown as text, never as markup.
export interface WebsiteLog {
  kind: LogKind;
  lines: string[];
  truncated: boolean;
  size_bytes: number;
  missing: boolean;
}

export const maxJobs = 50;
export const maxCommandBytes = 1024;
export const readTimeoutMs = 15000;
export const changeTimeoutMs = 60000;

// ---- The job grammar, as the account service checks it -------------------

// minute, hour, day of month, month, day of week (0 and 7 are Sunday).
const fields: readonly { name: string; lo: number; hi: number }[] = [
  { name: "minute", lo: 0, hi: 59 }, { name: "hour", lo: 0, hi: 23 }, { name: "day of month", lo: 1, hi: 31 },
  { name: "month", lo: 1, hi: 12 }, { name: "day of week", lo: 0, hi: 7 },
];

function number(text: string): number | undefined {
  return /^[0-9]{1,2}$/.test(text) ? Number(text) : undefined;
}

function fieldValid(field: string, lo: number, hi: number): boolean {
  if (field === "") return false;
  return field.split(",").every((item) => {
    const [range, step, extra] = item.split("/");
    if (extra !== undefined) return false;
    if (step !== undefined) {
      const n = number(step);
      if (n === undefined || n < 1 || n > hi) return false;
    }
    if (range === "*") return true;
    const [a, b, more] = range.split("-");
    if (more !== undefined) return false;
    const first = number(a);
    if (first === undefined) return false;
    if (b === undefined) return step === undefined && first >= lo && first <= hi;
    const last = number(b);
    return last !== undefined && first >= lo && last <= hi && first <= last;
  });
}

// Spaces and tabs between fields become one space, as the server needs.
export const normalizeSchedule = (value: string): string => value.trim().split(/[ \t]+/).join(" ");

// What is wrong with a schedule, in words, or undefined. The same rules as
// the account service: five fields, each *, */step, n, n-m, n-m/step or a
// comma list of these; no names, no @ shortcuts.
export function scheduleProblem(value: string): string | undefined {
  const schedule = normalizeSchedule(value);
  if (schedule === "") return "Enter a schedule, or choose one from the list.";
  if (schedule.length > 100) return "The schedule is longer than 100 characters.";
  if (schedule.startsWith("@")) return "Shortcuts such as @daily are not supported. Choose a schedule from the list instead.";
  const parts = schedule.split(" ");
  if (parts.length !== 5) return "A schedule has five fields: minute, hour, day of month, month and day of week.";
  for (let i = 0; i < 5; i++) {
    const { name, lo, hi } = fields[i];
    if (!fieldValid(parts[i], lo, hi)) return `The ${name} field "${parts[i]}" is not valid. Use *, */step, a number from ${lo} to ${hi}, a range such as ${lo}-${Math.min(lo + 4, hi)}, or a comma list.`;
  }
  return undefined;
}

const encoder = new TextEncoder();

// What is wrong with a command, in words, or undefined.
export function commandProblem(value: string): string | undefined {
  if (value.trim() === "") return "Enter the command to run.";
  if (value !== value.trim()) return "Remove the spaces at the start or end of the command.";
  if (encoder.encode(value).length > maxCommandBytes) return "The command is longer than 1024 bytes. Put it in a script in the website's home folder and run the script.";
  if (/[\p{Cc}\u2028\u2029]/u.test(value)) return "The command must be one line, without tabs.";
  if (value.includes("%")) return "The command contains %, which cron turns into a new line. Put the command in a script and schedule the script.";
  if (value.startsWith("-") || value.startsWith("*")) return "The command starts with - or *, which cron reads as part of the schedule line. Start it with the program to run.";
  return undefined;
}

// ---- Presets ----------------------------------------------------------------

export interface CronPreset { id: string; label: string; schedule: string }
export const cronPresets: readonly CronPreset[] = [
  { id: "every-5-minutes", label: "Every 5 minutes", schedule: "*/5 * * * *" },
  { id: "every-15-minutes", label: "Every 15 minutes", schedule: "*/15 * * * *" },
  { id: "hourly", label: "Every hour", schedule: "0 * * * *" },
  { id: "daily", label: "Every day at 03:00", schedule: "0 3 * * *" },
  { id: "weekly", label: "Every Sunday at 03:00", schedule: "0 3 * * 0" },
  { id: "monthly", label: "On the 1st of every month at 03:00", schedule: "0 3 1 * *" },
];

// A schedule in words when it is one of the presets.
export function scheduleLabel(schedule: string): string | undefined {
  return cronPresets.find((preset) => preset.schedule === schedule)?.label;
}

const weekdays = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const months = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
// The days every year has.
const monthDays = [31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];
const listed = (items: string[]) => items.length < 2 ? items.join("") : `${items.slice(0, -1).join(", ")} and ${items[items.length - 1]}`;
const ordinal = (n: number) => `${n}${n % 10 === 1 && n !== 11 ? "st" : n % 10 === 2 && n !== 12 ? "nd" : n % 10 === 3 && n !== 13 ? "rd" : "th"}`;
const two = (n: number) => String(n).padStart(2, "0");

// The days of a weekday field written as one range or as single days.
function dayWords(field: string): string | undefined {
  if (field === "0-6" || field === "0-7" || field === "1-7") return "Every day";
  if (field === "1-5") return "Monday to Friday";
  const range = /^([0-7])-([0-7])$/.exec(field);
  if (range) return Number(range[1]) < Number(range[2]) ? `${weekdays[Number(range[1])]} to ${weekdays[Number(range[2]) % 7]}` : undefined;
  if (!/^[0-7](,[0-7])*$/.test(field)) return undefined;
  const days = [...new Set(field.split(",").map((day) => Number(day) % 7))].sort((a, b) => (a || 7) - (b || 7));
  return listed(days.map((day) => `${weekdays[day]}s`));
}

// A schedule in words, for the plain shapes only: the ones a person can check
// at a glance. Anything else is undefined, and the panel shows the schedule
// as it is, not a guess at it.
export function scheduleWords(schedule: string): string | undefined {
  const preset = scheduleLabel(schedule);
  if (preset) return preset;
  if (scheduleProblem(schedule)) return undefined;
  const [minute, hour, day, month, weekday] = normalizeSchedule(schedule).split(" ") as [string, string, string, string, string];
  const at = number(minute), every = /^\*\/([0-9]{1,2})$/.exec(minute);
  const anyDate = day === "*" && month === "*" && weekday === "*";
  if (anyDate && hour === "*") {
    if (minute === "*") return "Every minute";
    // */7 starts again each hour, so it is not "every 7 minutes".
    if (every && Number(every[1]) === 1) return "Every minute";
    if (every) return 60 % Number(every[1]) === 0 ? `Every ${Number(every[1])} minutes` : undefined;
    return at === undefined ? undefined : `Every hour at minute ${at}`;
  }
  if (at === undefined) return undefined;
  const hours = /^\*\/([0-9]{1,2})$/.exec(hour);
  if (anyDate && hours) return Number(hours[1]) > 1 && 24 % Number(hours[1]) === 0 ? `Every ${Number(hours[1])} hours${at ? ` at minute ${at}` : ""}` : undefined;
  const h = number(hour);
  if (h === undefined) return undefined;
  const time = `${two(h)}:${two(at)}`;
  if (anyDate) return `Every day at ${time}`;
  if (day === "*" && month === "*") {
    const days = dayWords(weekday);
    return days && `${days} at ${time}`;
  }
  const date = number(day);
  // With both a date and a weekday, cron runs on either: left as it is.
  if (date === undefined || weekday !== "*") return undefined;
  if (month === "*") return date > 28 ? `On the ${ordinal(date)} of each month that has one, at ${time}` : `On the ${ordinal(date)} of every month at ${time}`;
  const m = number(month);
  // 31 April never comes and 29 February not every year: no words for those.
  if (m === undefined || date > monthDays[m - 1]) return undefined;
  return `Every year on ${date} ${months[m - 1]} at ${time}`;
}

// What one log is for, and how much of it the page shows.
export function logSummary(kind: LogKind, log: WebsiteLog): string {
  const name = kind === "access" ? "access log" : "error log";
  const what = kind === "access" ? "Every request to the website." : "What went wrong, such as PHP errors.";
  if (log.missing) return `${what} No ${name} yet.`;
  if (log.lines.length === 0) return `${what} The ${name} is empty.`;
  const shown = log.lines.length === 1 ? "The newest line" : `The newest ${log.lines.length} lines, last at the bottom`;
  return `${what} ${shown}${log.truncated ? `, of ${formatBytes(log.size_bytes)}` : ""}.`;
}

// ---- Showing values ----------------------------------------------------------

// Kept for the screens that still call it; new code calls lib/format.
export const bytesLabel = formatBytes;

// The server's UTC offset from its clock, such as "UTC+04:00".
export function serverZone(serverTime: string): string {
  const m = /([+-]\d{2}:\d{2}|Z)$/.exec(serverTime);
  if (!m) return "the server's time zone";
  return m[1] === "Z" || m[1] === "+00:00" ? "UTC" : `UTC${m[1]}`;
}

// A run time on the server's own clock, as cron reads schedules: the
// wall-clock part of the RFC 3339 text, which carries the server's offset.
export function serverClock(value: string, locale?: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(value);
  if (!m) return "Never: the schedule names no date that comes";
  const [, y, mo, d, h, mi] = m.map(Number);
  const wall = new Date(Date.UTC(y, mo - 1, d, h, mi));
  return (globalThis.panelDate ?? String)(new Intl.DateTimeFormat(locale ?? globalThis.panelLocale, { dateStyle: "medium", timeStyle: "short", timeZone: "UTC" }).format(wall));
}

// How long a run that Run now started may take (hostaccounts.CronNowLimit).
export const cronNowMinutes = 15;

// How a job's last run went, in words. when is the run's start as serverClock
// gives it; next is what the code usually means, where it is one of the few
// the shell gives a meaning. A run that goes on comes before the one that
// ended, whose failure stays in view (failed).
// took is how long an ended run took; the times are whole seconds.
export interface CronRunWords { tone: "success" | "danger" | "info" | "neutral"; text: string; when?: string; took?: string; next?: string }
const codeMeans: Record<number, string> = {
  126: "The command was found but could not be run. Check that the file may be executed.",
  127: "The command was not found. Cron looks in /usr/bin and /bin only: write the program's whole path.",
  137: "It was killed, often because the website reached its memory limit.",
};
export function cronRunWords(job: CronEntry, locale?: string): CronRunWords[] {
  const out: CronRunWords[] = [];
  if (job.running_since) out.push({ tone: "info", text: "Running since", when: serverClock(job.running_since, locale) });
  const run = job.last_run;
  if (run) {
    const when = serverClock(run.started, locale);
    const seconds = run.ended ? (Date.parse(run.ended) - Date.parse(run.started)) / 1000 : NaN;
    const took = seconds >= 0 ? `Took ${seconds < 1 ? "less than 1\u00a0s" : formatDuration(seconds)}` : undefined;
    if (run.result === "worked") out.push({ tone: "success", text: "Worked", when, took });
    else if (run.result === "stopped") out.push({ tone: "danger", text: "Stopped before it finished", when, next: `The server restarted, the website was suspended, a run started with Run now passed ${cronNowMinutes} minutes, or something ended it.` });
    else out.push({ tone: "danger", text: `Failed with exit code ${run.exit_code}`, when, took, next: codeMeans[run.exit_code] });
  }
  return out.length ? out : [{ tone: "neutral", text: "Not known yet" }];
}

// Why no result is kept, for who reads the page: what happened, what it
// means, and the next step. The step for a fault of the server is an admin's;
// a customer's page names the host there.
export function cronNotKept(cron: WebsiteCron): { why: string; next: string; button: string; fault: boolean } | undefined {
  if (cron.recorded || cron.jobs.length === 0) return undefined;
  return cron.record_fault
    ? { fault: true, why: "How these jobs end cannot be kept: the server could not write the file that does it. The jobs run as usual.", next: "Check that the server's disk has room and that the folder under Technical details belongs to root, with no right to write for others. Then try again.", button: "Try again" }
    : { fault: false, why: "How these jobs end is not kept: they were saved before the panel could do that, or changed outside it.", next: "Save them again, and each job's next run shows here. The jobs stay as they are listed.", button: "Save them again" };
}

// From this share of a limit the panel warns that it is close: the disk
// gauge changes colour and the Overview says so.
export const usageWarningPercent = 80;

// A website is full when less than this is left: the file system refuses the
// write that would pass the limit, so what is used stops just short of it.
// websiteFullKiB in internal/alerts/checks.go is the same.
const diskFullBytes = 1024 * 1024;

// near: at or past usageWarningPercent of the limit (true when full, too).
// percent: 100 only when full.
export interface DiskUse { used: string; limit?: string; percent?: number; near: boolean; full: boolean }
export function diskUse(usage: WebsiteUsage): DiskUse {
  const used = bytesLabel(usage.disk_used_bytes);
  if (usage.disk_limit_bytes <= 0) return { used, near: false, full: false };
  const near = usage.disk_used_bytes * 100 >= usage.disk_limit_bytes * usageWarningPercent;
  const full = near && usage.disk_limit_bytes - usage.disk_used_bytes < diskFullBytes;
  const percent = full ? 100 : Math.min(99, Math.round((usage.disk_used_bytes / usage.disk_limit_bytes) * 100));
  return { used, limit: bytesLabel(usage.disk_limit_bytes), percent, near, full };
}

// Without a translator the words are the English as written, with each
// {name} filled in.
const english: Say = (text, params) => text.replace(/\{(\w+)\}/g, (whole, name: string) => params && name in params ? String(params[name]) : whole);

// "November 2026" from "2026-11".
export function monthLabel(month: string, locale?: string): string {
  const m = /^(\d{4})-(\d{2})$/.exec(month);
  if (!m) return month;
  return (globalThis.panelDate ?? String)(new Intl.DateTimeFormat(locale ?? globalThis.panelLocale, { month: "long", year: "numeric", timeZone: "UTC" }).format(new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, 1))));
}

// A month's traffic, beside what the website's plan names for a month when it
// names any (gib). Nothing is cut off when it is used up. near is the line of
// the alert (internal/alerts, WebsiteTrafficNearPercent).
export const trafficNearPercent = 80;
export interface TrafficUse { words: string; limit: number; near: boolean; over: boolean }
export function trafficUse(usage: WebsiteUsage, gib = 0, say: Say = english): TrafficUse {
  const limit = gib * 1024 ** 3;
  const amount = { used: formatBytes(usage.traffic_bytes), limit: formatBytes(limit), month: monthLabel(usage.traffic_month) };
  const words = limit ? usage.traffic_complete ? say("{used} of {limit} in {month}", amount) : say("{used} of {limit} in {month} so far", amount)
    : usage.traffic_complete ? say("{used} in {month}", amount) : say("{used} in {month} so far", amount);
  return {
    words, limit, near: limit > 0 && usage.traffic_bytes * 100 >= limit * trafficNearPercent, over: limit > 0 && usage.traffic_bytes >= limit,
  };
}

// ---- Reading the server's answers ----------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const whole = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const runTime = (v: unknown): v is string => v === "" || (text(v) && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(Z|[+-]\d{2}:\d{2})$/.test(v));

function parseCronRun(v: unknown): CronRun | undefined {
  if (!object(v) || (v.result !== "worked" && v.result !== "failed" && v.result !== "stopped")) return undefined;
  if (!runTime(v.started) || v.started === "" || !(v.ended === undefined || (runTime(v.ended) && v.ended !== ""))) return undefined;
  if (!whole(v.exit_code) || v.exit_code > 255 || !(v.output === undefined || text(v.output))) return undefined;
  return { result: v.result, started: v.started, exit_code: v.exit_code, ...(v.ended === undefined ? {} : { ended: v.ended as string }), ...(v.output === undefined ? {} : { output: v.output }) };
}

export function parseWebsiteCron(v: unknown): WebsiteCron | undefined {
  if (!object(v) || !Array.isArray(v.jobs) || v.jobs.length > maxJobs || v.max_jobs !== maxJobs || !runTime(v.server_time) || v.server_time === "") return undefined;
  if (!whole(v.revision) || v.revision < 1 || !text(v.state) || !/^[a-z_]{1,40}$/.test(v.state) || !(v.recorded === undefined || typeof v.recorded === "boolean") || !(v.record_fault === undefined || typeof v.record_fault === "boolean")) return undefined;
  const recorded = v.recorded !== false;
  const jobs: CronEntry[] = [];
  for (const j of v.jobs) {
    if (!object(j) || !text(j.schedule) || !text(j.command) || !runTime(j.next_run)) return undefined;
    if (scheduleProblem(j.schedule) || commandProblem(j.command)) return undefined;
    const job: CronEntry = { schedule: j.schedule, command: j.command, next_run: j.next_run as string };
    // Names the job for Run now.
    if (j.id !== undefined) {
      if (!text(j.id) || !/^[a-f0-9]{16}$/.test(j.id)) return undefined;
      job.id = j.id;
    }
    if (j.running_since !== undefined) {
      if (!runTime(j.running_since) || j.running_since === "") return undefined;
      job.running_since = j.running_since;
    }
    if (j.last_run !== undefined) {
      const run = parseCronRun(j.last_run);
      if (!run) return undefined;
      job.last_run = run;
    }
    // A run from before the record stopped may not be the last one.
    if (!recorded) { delete job.last_run; delete job.running_since; }
    jobs.push(job);
  }
  return { jobs, max_jobs: maxJobs, server_time: v.server_time as string, revision: v.revision, state: v.state, recorded, ...(v.record_fault ? { record_fault: true as const } : {}) };
}

export function parseWebsiteLog(v: unknown, kind: LogKind): WebsiteLog | undefined {
  if (!object(v) || v.kind !== kind || !Array.isArray(v.lines) || v.lines.length > 200 || !v.lines.every(text)) return undefined;
  if (typeof v.truncated !== "boolean" || typeof v.missing !== "boolean" || !whole(v.size_bytes)) return undefined;
  return { kind, lines: [...v.lines], truncated: v.truncated, size_bytes: v.size_bytes, missing: v.missing };
}

// ---- Errors -------------------------------------------------------------------

type Operation = "jobs" | "save-jobs" | "run-job" | "log" | "usage";
const whatFailed: Record<Operation, string> = {
  jobs: "The cron jobs could not be loaded.",
  "save-jobs": "The cron jobs were not saved.",
  "run-job": "The job was not started.",
  log: "The log could not be loaded.",
  usage: "The usage could not be loaded.",
};
const seeItNow = "Reload the page to see the cron jobs as they are now before you try again.";
const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". next is the admin's step and may name the
// server and its services. customerNext is set where it does: the part of
// the step a customer's own login can do. The screen then adds who to ask
// (problemFrom in websites/state.ts); undefined means next suits both.
export class SiteToolsApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly customerNext: string | undefined;
  readonly technical: string;
  constructor(status: number, what: string, why: string, next: string, technical: string, customerNext?: string) {
    super(what);
    this.name = "SiteToolsApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext;
  }
}

function serverText(v: unknown, limit = 500): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// internal: a name the words leave out, for "Technical details".
function explain(operation: Operation, status: number, detail: string): { why: string; next: string; customerNext?: string; internal?: string } {
  const change = operation === "save-jobs" || operation === "run-job";
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: detail || "That website was not found.", next: "Go back to Websites and choose it again." };
    case 409: return { why: detail || "The website changed or was busy.", next: seeItNow };
    case 413: case 422: return { why: detail || "The server did not accept the jobs.", next: "Correct the job named above, then save again." };
    case 503: return {
      why: detail || "A part of the server that this needs is not available right now.", ...(detail ? {} : { internal: "no detail from the server; HTTP 503 here usually means the account service is not running" }),
      next: change ? seeItNow : "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: change ? seeItNow : "Try again in a minute.",
    };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: change ? seeItNow : "Try again. If it keeps failing, check the Sifruno service log.", customerNext: change ? seeItNow : "Try again." };
  }
}

const unexpected = (operation: Operation, where: string) => new SiteToolsApiError(0,
  operation === "save-jobs" ? "The panel could not confirm the change." : whatFailed[operation],
  "The server's answer was not in the form the panel expects.",
  operation === "save-jobs" ? seeItNow : versions,
  `${where}: response did not match the contract`, operation === "save-jobs" ? seeItNow : "Reload the page.");

async function request(operation: Operation, url: string, options: { method?: "GET" | "POST"; body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal }): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const sent = method === "POST";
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
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const what = sent ? "The panel could not confirm the change." : whatFailed[operation];
      if (timedOut) throw new SiteToolsApiError(0, what, `The server did not answer within ${Math.round(options.timeoutMs / 1000)} seconds.`, sent ? seeItNow : "Try again.", `${where}: no answer in time`, sent ? seeItNow : "Try again.");
      const cancelled = Boolean(options.signal?.aborted);
      throw new SiteToolsApiError(0, what, cancelled ? "The request was cancelled." : "The panel could not reach its server.", sent ? seeItNow : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}`,
        sent ? seeItNow : "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? serverText(problem.errors[0].message, 300) : "";
      const { why, next, customerNext, internal } = explain(operation, response.status, serverText(problem.detail, 900));
      throw new SiteToolsApiError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${first ? `; ${first}` : ""}${internal ? `; ${internal}` : ""}`, customerNext);
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

function siteURL(operation: Operation, accountId: string, suffix: string): string {
  if (!validAccountId(accountId)) throw new SiteToolsApiError(404, whatFailed[operation], "This page does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");
  return `/api/v1/websites/sites/${accountId}${suffix}`;
}

export async function getCron(accountId: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteCron> {
  const url = siteURL("jobs", accountId, "/cron");
  const cron = parseWebsiteCron(await request("jobs", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!cron) throw unexpected("jobs", `GET ${url}`);
  return cron;
}

// Starts one saved job now. The request holds a new value for each press, so
// one that is sent twice starts one run, and no command: the server runs the
// job as it was saved. The answer is the list with the job running, or with
// how the run ended when it was over at once.
export async function runCron(accountId: string, revision: number, job: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteCron> {
  const url = siteURL("run-job", accountId, "/cron/run");
  const session = await request("run-job", "/api/v1/session", { timeoutMs: readTimeoutMs, signal: options.signal }).catch((error) => {
    if (error instanceof SiteToolsApiError && error.status === 401) throw new SiteToolsApiError(401, whatFailed["run-job"], "Your sign-in has ended.", "Sign in again, then try again.", "GET /api/v1/session returned HTTP 401; nothing was sent");
    throw error;
  });
  if (!validSession(session) || !session.authenticated) throw new SiteToolsApiError(401, whatFailed["run-job"], "Your sign-in has ended.", "Sign in again, then try again.", "GET /api/v1/session: not signed in; nothing was sent");
  const press = Array.from(globalThis.crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
  const body = { job, expected_revision: revision, request: press };
  const cron = parseWebsiteCron(await request("run-job", url, { method: "POST", body, csrf: session.csrf_token, timeoutMs: changeTimeoutMs, signal: options.signal }));
  if (!cron) throw unexpected("run-job", `POST ${url}`);
  return cron;
}

// Saves the whole job list at the revision the section read. Nothing has
// been sent when the session check fails.
export async function saveCron(accountId: string, revision: number, jobs: CronJob[], options: { signal?: AbortSignal } = {}): Promise<WebsiteCron> {
  const url = siteURL("save-jobs", accountId, "/cron");
  const session = await request("save-jobs", "/api/v1/session", { timeoutMs: readTimeoutMs, signal: options.signal }).catch((error) => {
    if (error instanceof SiteToolsApiError && error.status === 401) throw new SiteToolsApiError(401, whatFailed["save-jobs"], "Your sign-in has ended.", "Sign in again, then try again.", "GET /api/v1/session returned HTTP 401; nothing was sent");
    throw error;
  });
  if (!validSession(session) || !session.authenticated) throw new SiteToolsApiError(401, whatFailed["save-jobs"], "Your sign-in has ended.", "Sign in again, then try again.", "GET /api/v1/session: not signed in; nothing was sent");
  const body = { jobs: jobs.map((j) => ({ schedule: j.schedule, command: j.command })), expected_revision: revision };
  const cron = parseWebsiteCron(await request("save-jobs", url, { method: "POST", body, csrf: session.csrf_token, timeoutMs: changeTimeoutMs, signal: options.signal }));
  if (!cron) throw unexpected("save-jobs", `POST ${url}`);
  return cron;
}

export async function getLog(accountId: string, kind: LogKind, options: { signal?: AbortSignal } = {}): Promise<WebsiteLog> {
  const url = siteURL("log", accountId, `/logs/${kind}`);
  const log = parseWebsiteLog(await request("log", url, { timeoutMs: readTimeoutMs, signal: options.signal }), kind);
  if (!log) throw unexpected("log", `GET ${url}`);
  return log;
}

export async function getUsage(accountId: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteUsage> {
  const url = siteURL("usage", accountId, "/usage");
  const usage = parseWebsiteUsage(await request("usage", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!usage) throw unexpected("usage", `GET ${url}`);
  return usage;
}
