// The services websites run on (/api/v1/hosting-services, an admin's own
// session only): what each does now, Restart, and the end of its log. The
// list, the restart and the logs are the Panel helper's; the words for them
// are here. Pure pieces and the three requests; no React.

export type ServiceState = "running" | "starting" | "stopping" | "stopped" | "failed";
export interface HostingService { id: string; unit: string; state: ServiceState; since?: string; restart: boolean }
export interface ServiceRestart { service: string; result: "running" | "restarted" | "failed"; at: string }
export interface HostingServices { items: HostingService[]; recent: ServiceRestart[] }
export type LogLevel = "" | "warning" | "error";
export interface ServiceLogLine { at?: string; level: LogLevel; program?: string; text: string }
export interface ServiceLog { service: string; problems: boolean; more: boolean; lines: ServiceLogLine[] }

export const servicesURL = "/api/v1/hosting-services";
export const servicesRoute = "GET /api/v1/hosting-services";
export const restartRoute = "POST /api/v1/hosting-services/{service}/restart";

// ---- Words --------------------------------------------------------------------

// What each is called, what in a sentence, and what does not work while it
// restarts. wholeServer has a log only: its problems, from every program.
export const wholeServer = "server";
interface Words { title: string; the: string; stops: string }
const words: Record<string, Words> = {
  web: { title: "Web server", the: "the web server", stops: "Websites may not answer for a few seconds. A long upload or download that is running may be cut off." },
  database: { title: "Databases", the: "the database server", stops: "Websites that use a database, such as every WordPress site, show an error for a few seconds." },
  email: { title: "Email", the: "the mail server", stops: "Email programs and webmail lose their connection for a few seconds. Mail sent to this server meanwhile is not lost: the sender's server tries again." },
  dns: { title: "DNS", the: "the name server", stops: "This server does not answer for the domains it hosts for a few seconds. Most visitors notice nothing, because their provider remembers the last answer." },
  cron: { title: "Cron jobs", the: "the service for cron jobs", stops: "A cron job that is due in this moment may be skipped. Jobs that are running go on." },
  ssh: { title: "SSH", the: "SSH", stops: "" },
  panel: { title: "Panel", the: "the panel", stops: "" },
  helper: { title: "Panel helper", the: "the Panel helper", stops: "" },
  [wholeServer]: { title: "The whole server", the: "the whole server", stops: "" },
};
const wordsOf = (id: string): Words => words[id] ?? { title: id, the: id, stops: "" };
export const serviceTitle = (id: string) => wordsOf(id).title;
export const serviceStops = (id: string) => wordsOf(id).stops;

// A stopped service is started, not restarted; the request is the same.
export const isDown = (state: ServiceState) => state === "stopped" || state === "failed";
export const restartQuestion = (service: HostingService) => `${isDown(service.state) ? "Start" : "Restart"} ${wordsOf(service.id).the}?`;
export function restartedWords(service: HostingService): string {
  const the = wordsOf(service.id).the;
  return `${the[0].toUpperCase()}${the.slice(1)} ${isDown(service.state) ? "is running again" : "was restarted and is running"}.`;
}

// The last restart asked for here, when is a time already in words.
export function lastRestart(services: HostingServices, id: string): ServiceRestart | undefined {
  return services.recent.find((row) => row.service === id);
}
export function restartWords(row: ServiceRestart, when: string): string {
  if (row.result === "failed") return `${when}, and it did not start`;
  return row.result === "restarted" ? when : `${when}, without a recorded end`;
}

// Which log the page shows: what the address asks for, or the first.
export function chosenLog(asked: string, items: readonly HostingService[]): string {
  return asked === wholeServer || items.some((item) => item.id === asked) ? asked : items[0]?.id ?? wholeServer;
}

// The lines that hold every word of the search, in any case.
export function findLines(lines: readonly ServiceLogLine[], query: string): ServiceLogLine[] {
  const wanted = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!wanted.length) return [...lines];
  return lines.filter((line) => {
    const held = `${line.program ?? ""} ${line.text}`.toLowerCase();
    return wanted.every((word) => held.includes(word));
  });
}

const lineCount = (n: number) => n === 1 ? "1 line" : `${n.toLocaleString(globalThis.panelLocale)} lines`;
export function logWords(log: ServiceLog, shown: number, query: string): string {
  const kind = log.problems ? (log.lines.length === 1 ? "warning or error" : "warnings and errors") : log.lines.length === 1 ? "line" : "lines";
  if (!log.lines.length) return log.problems ? "No warnings or errors in this log." : "This log is empty.";
  const all = `${log.more ? "The last " : ""}${log.lines.length.toLocaleString(globalThis.panelLocale)} ${kind}`;
  return query.trim() ? `${lineCount(shown)} found in ${all.replace(/^The/, "the")}.` : `${all}, the newest at the end.`;
}

// As it is copied: the time as the server gave it, so that two readers in
// two places talk about the same line.
export const logText = (lines: readonly ServiceLogLine[]) => lines.map((line) => [line.at, line.level.toUpperCase(), line.program, line.text].filter(Boolean).join(" ")).join("\n");

// ---- Reading the server's answer ------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const time = (v: unknown): v is string => text(v) && v.length <= 40 && !Number.isNaN(Date.parse(v));
const word = (v: unknown): v is string => text(v) && /^[a-z]{2,16}$/.test(v);
const states: readonly string[] = ["running", "starting", "stopping", "stopped", "failed"];
const results: readonly string[] = ["running", "restarted", "failed"];

export function parseHostingServices(v: unknown): HostingServices | undefined {
  if (!object(v) || !Array.isArray(v.items) || !Array.isArray(v.recent) || v.items.length > 32 || v.recent.length > 64) return undefined;
  const items: HostingService[] = [];
  for (const item of v.items) {
    if (!object(item) || !word(item.id) || !text(item.unit) || !states.includes(item.state as string) || typeof item.restart !== "boolean" || (item.since !== undefined && !time(item.since))) return undefined;
    items.push({ id: item.id, unit: item.unit, state: item.state as ServiceState, restart: item.restart, ...(item.since !== undefined ? { since: item.since as string } : {}) });
  }
  const recent: ServiceRestart[] = [];
  for (const row of v.recent) {
    if (!object(row) || !word(row.service) || !results.includes(row.result as string) || !time(row.at)) return undefined;
    recent.push({ service: row.service, result: row.result as ServiceRestart["result"], at: row.at });
  }
  return { items, recent };
}

export function parseServiceLog(v: unknown, service: string): ServiceLog | undefined {
  if (!object(v) || v.service !== service || typeof v.problems !== "boolean" || typeof v.more !== "boolean" || !Array.isArray(v.lines) || v.lines.length > 1000) return undefined;
  const lines: ServiceLogLine[] = [];
  for (const line of v.lines) {
    if (!object(line) || !text(line.text) || (line.at !== undefined && !time(line.at)) || (line.program !== undefined && !text(line.program))) return undefined;
    if (line.level !== undefined && line.level !== "warning" && line.level !== "error") return undefined;
    lines.push({ text: line.text, level: line.level ?? "", ...(line.at !== undefined ? { at: line.at as string } : {}), ...(line.program ? { program: line.program as string } : {}) });
  }
  return { service, problems: v.problems, more: v.more, lines };
}

// ---- Errors ---------------------------------------------------------------------

export type Operation = "read" | "log" | "restart";
export const whatFailed: Record<Operation, string> = {
  read: "The services could not be loaded.",
  log: "The log could not be loaded.",
  restart: "The service was not restarted.",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". busy: work that needs the service is running,
// and "Restart anyway" is a choice.
export class HostingServicesError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly busy: boolean;
  constructor(status: number, what: string, why: string, next: string, technical: string, busy = false) {
    super(what);
    this.name = "HostingServicesError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.busy = busy;
  }
}

function serverText(v: unknown, limit: number): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// The server's own sentence says what to do next, where it has one.
function explain(operation: Operation, status: number, detail: string): { why: string; next: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "Only an admin of this server can do this.", next: "Reload the page, sign in as an admin if asked, and try again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    default: return detail ? { why: detail, next: "" } : { why: `The server answered with an error (HTTP ${status}).`, next: operation === "restart" ? "Reload the page to see what the service does, then try again." : "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

// ---- Requests ---------------------------------------------------------------------

export const readTimeoutMs = 40000;
// The Panel helper gives a restart three minutes.
export const restartTimeoutMs = 5 * 60 * 1000;

async function request(operation: Operation, url: string, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<unknown> {
  const sent = operation === "restart";
  const method = sent ? "POST" : "GET";
  const where = `${method} ${url}`;
  const limit = sent ? restartTimeoutMs : readTimeoutMs;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, limit);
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
      const what = sent ? "The panel could not confirm the restart." : whatFailed[operation];
      const next = sent ? "Reload the page to see what the service does now." : "Check that Sifruno is running and this computer is online, then try again.";
      const seconds = Math.round(limit / 1000);
      if (timedOut) throw new HostingServicesError(0, what, `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new HostingServicesError(0, what, cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
      const technical = serverText(first.message, 4000);
      const { why, next } = explain(operation, response.status, serverText(problem.detail, 900));
      throw new HostingServicesError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${technical ? `; ${technical}` : ""}`, response.status === 409 && problem.error === "service_busy");
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

const unexpected = (operation: Operation, where: string) => new HostingServicesError(0, operation === "restart" ? "The panel could not confirm the restart." : whatFailed[operation],
  "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the services contract`);

export async function getHostingServices(options: { signal?: AbortSignal } = {}): Promise<HostingServices> {
  const services = parseHostingServices(await request("read", servicesURL, options));
  if (!services) throw unexpected("read", `GET ${servicesURL}`);
  return services;
}

export async function getServiceLog(service: string, problems: boolean, options: { signal?: AbortSignal } = {}): Promise<ServiceLog> {
  const url = `${servicesURL}/${encodeURIComponent(service)}/log${problems ? "?problems=true" : ""}`;
  const log = parseServiceLog(await request("log", url, options), service);
  if (!log) throw unexpected("log", `GET ${url}`);
  return log;
}

export async function restartService(service: string, evenIfBusy: boolean, csrf: string, options: { signal?: AbortSignal } = {}): Promise<HostingServices> {
  if (!csrf) throw new HostingServicesError(401, whatFailed.restart, "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  const url = `${servicesURL}/${encodeURIComponent(service)}/restart`;
  const services = parseHostingServices(await request("restart", url, { body: evenIfBusy ? { even_if_busy: true } : {}, csrf, signal: options.signal }));
  if (!services) throw unexpected("restart", `POST ${url}`);
  return services;
}
