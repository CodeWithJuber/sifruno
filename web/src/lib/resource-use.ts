import { SiteToolsApiError } from "./site-tools-api";
import { validAccountId } from "./websites-api";

// A website's CPU and memory use: reading the server's answer and putting it
// into words and lines. The layout is websites/ResourceUseSection.tsx.

export interface ResourceReading {
  at: string;
  running: boolean;
  // 100 is one CPU; absent for the first reading after the panel starts.
  cpu_percent?: number;
  memory_bytes: number;
  cache_bytes: number;
  processes: number;
  held_back: boolean;
}
export interface ResourcePoint {
  start: string;
  cpu_percent_average?: number;
  cpu_percent_highest?: number;
  memory_bytes_average: number;
  memory_bytes_highest: number;
  held_back_seconds: number;
  // Stopped at the website's memory limit, and because the server ran short.
  oom_kills: number;
  server_oom_kills: number;
}
export interface ResourceSeries { step_seconds: number; points: ResourcePoint[]; held_back_seconds: number; oom_kills: number; server_oom_kills: number }
export interface ResourceUse {
  available: boolean;
  // The server's clock when it answered: where the charts end.
  server_time: string;
  now?: ResourceReading;
  // Absent: no limit is set, or the server reports none.
  cpu_limit_percent?: number;
  memory_limit_bytes?: number;
  process_limit?: number;
  day: ResourceSeries;
  week: ResourceSeries;
}
export type Range = "day" | "week";

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const whole = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const amount = (v: unknown): v is number => typeof v === "number" && Number.isFinite(v) && v >= 0;
const time = (v: unknown): v is string => typeof v === "string" && !Number.isNaN(Date.parse(v));
const maybe = <T,>(v: unknown, ok: (v: unknown) => v is T): v is T | undefined => v === undefined || ok(v);

function parsePoint(v: unknown): ResourcePoint | undefined {
  if (!object(v) || !time(v.start) || !maybe(v.cpu_percent_average, amount) || !maybe(v.cpu_percent_highest, amount)) return undefined;
  if (!whole(v.memory_bytes_average) || !whole(v.memory_bytes_highest) || !whole(v.held_back_seconds) || !whole(v.oom_kills) || !whole(v.server_oom_kills)) return undefined;
  return {
    start: v.start, memory_bytes_average: v.memory_bytes_average, memory_bytes_highest: v.memory_bytes_highest, held_back_seconds: v.held_back_seconds, oom_kills: v.oom_kills, server_oom_kills: v.server_oom_kills,
    ...(v.cpu_percent_average !== undefined ? { cpu_percent_average: v.cpu_percent_average } : {}),
    ...(v.cpu_percent_highest !== undefined ? { cpu_percent_highest: v.cpu_percent_highest } : {}),
  };
}

// The server sends at most a day of 5-minute points.
const maxPoints = 288;

function parseSeries(v: unknown): ResourceSeries | undefined {
  if (!object(v) || !whole(v.step_seconds) || v.step_seconds < 1 || !Array.isArray(v.points) || v.points.length > maxPoints || !whole(v.held_back_seconds) || !whole(v.oom_kills) || !whole(v.server_oom_kills)) return undefined;
  const points = v.points.map(parsePoint);
  if (points.some((p) => !p)) return undefined;
  return { step_seconds: v.step_seconds, points: points as ResourcePoint[], held_back_seconds: v.held_back_seconds, oom_kills: v.oom_kills, server_oom_kills: v.server_oom_kills };
}

function parseReading(v: unknown): ResourceReading | undefined {
  if (!object(v) || !time(v.at) || typeof v.running !== "boolean" || typeof v.held_back !== "boolean" || !maybe(v.cpu_percent, amount)) return undefined;
  if (!whole(v.memory_bytes) || !whole(v.cache_bytes) || !whole(v.processes)) return undefined;
  return { at: v.at, running: v.running, held_back: v.held_back, memory_bytes: v.memory_bytes, cache_bytes: v.cache_bytes, processes: v.processes, ...(v.cpu_percent !== undefined ? { cpu_percent: v.cpu_percent } : {}) };
}

export function parseResourceUse(v: unknown): ResourceUse | undefined {
  if (!object(v) || typeof v.available !== "boolean" || !time(v.server_time) || !maybe(v.cpu_limit_percent, whole) || !maybe(v.memory_limit_bytes, whole) || !maybe(v.process_limit, whole)) return undefined;
  const now = v.now === undefined ? undefined : parseReading(v.now);
  const day = parseSeries(v.day), week = parseSeries(v.week);
  if ((v.now !== undefined && !now) || !day || !week) return undefined;
  return {
    available: v.available, server_time: v.server_time, day, week, ...(now ? { now } : {}),
    ...(v.cpu_limit_percent ? { cpu_limit_percent: v.cpu_limit_percent } : {}),
    ...(v.memory_limit_bytes ? { memory_limit_bytes: v.memory_limit_bytes } : {}),
    ...(v.process_limit ? { process_limit: v.process_limit } : {}),
  };
}

const what = "CPU and memory use could not be loaded.";
const timeoutMs = 30_000;

export async function getResourceUse(accountId: string, options: { signal?: AbortSignal } = {}): Promise<ResourceUse> {
  const url = `/api/v1/websites/sites/${accountId}/resource-use`;
  if (!validAccountId(accountId)) throw new SiteToolsApiError(404, what, "This page does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) cancel();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, { credentials: "same-origin", cache: "no-store", signal: controller.signal, headers: { Accept: "application/json" } });
    } catch {
      throw new SiteToolsApiError(0, what, "The panel could not reach its server.", "Check that Sifruno is running and this computer is online, then try again.", `GET ${url}: network error or no answer`, "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const detail = object(value) && typeof value.detail === "string" ? value.detail.replace(/\p{Cc}+/gu, " ").trim().slice(0, 900) : "";
      const signedOut = response.status === 401;
      throw new SiteToolsApiError(response.status, what, signedOut ? "Your sign-in has ended." : detail || `The server answered with an error (HTTP ${response.status}).`,
        signedOut ? "Sign in again, then try again." : "Try again in a minute. If it keeps failing, check the Sifruno service log.", `GET ${url} returned HTTP ${response.status}`,
        signedOut ? undefined : "Try again in a minute.");
    }
    const use = parseResourceUse(value);
    if (!use) throw new SiteToolsApiError(0, what, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `GET ${url}: response did not match the contract`, "Reload the page.");
    return use;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

// ---- Words -------------------------------------------------------------------

const number = (n: number, digits: number) => new Intl.NumberFormat(globalThis.panelLocale, { maximumFractionDigits: digits }).format(n);

// CPUs from a percentage: 40 → "0.4", 125 → "1.25". Two decimals, as a
// limit can be any whole percentage.
function cpus(percent: number): string {
  const n = percent / 100;
  if (n > 0 && n < 0.01) return `less than ${number(0.01, 2)}`;
  return number(n, 2);
}
const unit = (percent: number) => percent > 100 ? "CPUs" : "CPU";

// "0.4 of 1 CPU", or "0.4 CPU" without a limit.
export function cpuText(percent: number, limit?: number): string {
  return limit ? `${cpus(percent)} of ${cpus(limit)} ${unit(limit)}` : `${cpus(percent)} ${unit(percent)}`;
}

// MB and GB of 1024, as the limits are written elsewhere in the panel.
export function memoryText(bytes: number): string {
  const mb = bytes / (1 << 20);
  if (mb >= 1024) return `${number(mb / 1024, 1)} GB`;
  if (mb > 0 && mb < 1) return "less than 1 MB";
  return `${number(mb, 0)} MB`;
}

export const memoryOf = (bytes: number, limit?: number) => limit ? `${memoryText(bytes)} of ${memoryText(limit)}` : memoryText(bytes);

// From this share of the memory limit the section says it is close.
export const memoryNear = (use: ResourceUse) => Boolean(use.now && use.memory_limit_bytes && use.now.memory_bytes >= use.memory_limit_bytes * 0.9);

export const rangeWords: Record<Range, { label: string; over: string; span: number }> = {
  day: { label: "Last day", over: "in the last day", span: 24 * 3600 },
  week: { label: "Last week", over: "in the last 7 days", span: 7 * 24 * 3600 },
};

const times = (n: number, one: string, many: string) => `${number(n, 0)} ${n === 1 ? one : many}`;

// From this much in a day or a week the section says the CPU limit was
// reached; less than a minute slows nobody.
const heldWorthSaying = 60;

export interface LimitEvent {
  id: "cpu" | "memory" | "server";
  label: string;
  text: string;
  // Within the last hour, so today's limit and server are the ones it met.
  recent: boolean;
}

// What happened to the website in a day or a week, as sentences. The last
// hour is read from the day's points.
export function limitEvents(use: ResourceUse, range: Range): LimitEvent[] {
  const series = use[range], over = rangeWords[range].over;
  const hourAgo = Date.parse(use.server_time) - 3600_000;
  const lately = use.day.points.filter((p) => Date.parse(p.start) + use.day.step_seconds * 1000 > hourAgo);
  const any = (of: (p: ResourcePoint) => number) => lately.reduce((n, p) => n + of(p), 0);
  const out: LimitEvent[] = [];
  if (series.held_back_seconds >= heldWorthSaying) {
    // Being held back just now counts, however little it adds up to yet.
    const recent = Boolean(use.now?.held_back) || any((p) => p.held_back_seconds) >= heldWorthSaying;
    const long = `about ${times(Math.round(series.held_back_seconds / 60), "minute", "minutes")} ${over}`;
    out.push({ id: "cpu", label: "CPU limit reached", recent, text: `${recent ? `Held back by its CPU limit for ${long}` : `Held back for ${long} by the CPU limit it had then`}. Pages and jobs ran more slowly then.` });
  }
  if (series.oom_kills > 0) {
    const recent = any((p) => p.oom_kills) > 0;
    out.push({ id: "memory", label: "Out of memory", recent, text: `The server stopped ${times(series.oom_kills, "process", "processes")} ${over} because the website was out of memory${recent ? "" : " under the limit it had then"}. The page or job that was running then failed.` });
  }
  if (series.server_oom_kills > 0) {
    const recent = any((p) => p.server_oom_kills) > 0;
    out.push({ id: "server", label: "Server out of memory", recent, text: `${times(series.server_oom_kills, "process", "processes")} of this website ${series.server_oom_kills === 1 ? "was" : "were"} stopped ${over} because the server itself ran out of memory. The website's limit was not the cause. The page or job that was running then failed.` });
  }
  return out;
}

// What to do now, for what happened in the last hour only.
export function nextSteps(events: LimitEvent[], who: { restricted: boolean; host: string }): { text: string; limits: boolean }[] {
  const recent = events.filter((e) => e.recent);
  const limits = recent.filter((e) => e.id !== "server").map((e) => e.id === "cpu" ? "CPU" : "memory");
  const out: { text: string; limits: boolean }[] = [];
  if (limits.length) out.push({ limits: true, text: who.restricted ? `Ask ${who.host} for a larger plan.` : `Raise the ${limits.join(" and ")} limit under Settings, or put the website on a larger plan.` });
  if (recent.some((e) => e.id === "server")) out.push({ limits: false, text: who.restricted ? `Tell ${who.host} that the server ran out of memory.` : "The server is short of memory. Check Health, then add memory or move websites to another server." });
  return out;
}

// When there is no current reading: the end of the newest point measured, or
// undefined when nothing was.
export function lastReading(use: ResourceUse): Date | undefined {
  const series = use.day.points.length ? use.day : use.week;
  const newest = series.points.at(-1);
  return newest && new Date(Math.min(Date.parse(newest.start) + series.step_seconds * 1000, Date.parse(use.server_time)));
}

export function summary(series: ResourceSeries) {
  let cpuSum = 0, cpuCount = 0, cpuHighest: number | undefined, memorySum = 0, memoryHighest = 0;
  for (const p of series.points) {
    if (p.cpu_percent_average !== undefined) { cpuSum += p.cpu_percent_average; cpuCount += 1; }
    if (p.cpu_percent_highest !== undefined) cpuHighest = Math.max(cpuHighest ?? 0, p.cpu_percent_highest);
    memorySum += p.memory_bytes_average;
    memoryHighest = Math.max(memoryHighest, p.memory_bytes_highest);
  }
  return { cpuAverage: cpuCount ? cpuSum / cpuCount : undefined, cpuHighest, memoryAverage: series.points.length ? memorySum / series.points.length : 0, memoryHighest };
}

// The two figures beside a chart's name.
export function chartFigures(kind: "cpu" | "memory", series: ResourceSeries): string {
  const s = summary(series);
  const highest = kind === "cpu" ? s.cpuHighest : series.points.length ? s.memoryHighest : undefined;
  const average = kind === "cpu" ? s.cpuAverage : series.points.length ? s.memoryAverage : undefined;
  if (highest === undefined || average === undefined) return "Nothing measured yet";
  const word = kind === "cpu" ? (v: number) => cpuText(v) : memoryText;
  return `Average ${word(average)}, highest ${word(highest)}`;
}

// The chart in a sentence, for a screen reader.
export function chartSentence(kind: "cpu" | "memory", series: ResourceSeries, range: Range, limit?: number): string {
  const name = kind === "cpu" ? "CPU" : "Memory";
  const s = summary(series);
  const highest = kind === "cpu" ? s.cpuHighest : series.points.length ? s.memoryHighest : undefined;
  const average = kind === "cpu" ? s.cpuAverage : series.points.length ? s.memoryAverage : undefined;
  if (highest === undefined || average === undefined) return `${name}: nothing was measured ${rangeWords[range].over} yet.`;
  const word = kind === "cpu" ? (v: number) => cpuText(v) : memoryText;
  const bound = limit ? ` The limit is ${word(limit)}.` : " No limit is set.";
  return `${name} ${rangeWords[range].over}: ${word(average)} on average, ${word(highest)} at most.${bound}`;
}

// The table under the charts: an hour a row for the day, a day a row for the
// week, on this browser's clock, newest first.
export interface Row { at: Date; cpuAverage?: number; cpuHighest?: number; memoryAverage: number; memoryHighest: number; heldSeconds: number; oomKills: number; serverOomKills: number }
export function tableRows(series: ResourceSeries, range: Range): Row[] {
  const groups = new Map<number, ResourcePoint[]>();
  for (const p of series.points) {
    const at = new Date(p.start);
    if (range === "day") at.setMinutes(0, 0, 0); else at.setHours(0, 0, 0, 0);
    const list = groups.get(at.getTime());
    if (list) list.push(p); else groups.set(at.getTime(), [p]);
  }
  return [...groups].sort((a, b) => b[0] - a[0]).map(([at, points]) => {
    const s = summary({ ...series, points });
    return {
      at: new Date(at), ...s,
      heldSeconds: points.reduce((n, p) => n + p.held_back_seconds, 0), oomKills: points.reduce((n, p) => n + p.oom_kills, 0),
      serverOomKills: points.reduce((n, p) => n + p.server_oom_kills, 0),
    };
  });
}

// The table's last column. Empty does not say the limit was never met: a
// website can swap at its memory limit, or be held back too briefly to count.
export function rowEvents(row: Row): string {
  return [
    row.heldSeconds ? row.heldSeconds < 60 ? "held back less than 1 min" : `held back ${number(Math.round(row.heldSeconds / 60), 0)} min` : "",
    row.oomKills ? `${number(row.oomKills, 0)} stopped at the memory limit` : "",
    row.serverOomKills ? `${number(row.serverOomKills, 0)} stopped, server out of memory` : "",
  ].filter(Boolean).join(", ") || "Nothing recorded";
}

// ---- Reading again -------------------------------------------------------------

// Every request keeps the sign-in alive, so a page nobody is at must stop
// asking: the server's idle limit is for that.
export const idleAfterMs = 10 * 60_000;

// Calls read every so often while the person was at the page lately. After a
// pause the first pointer, key or focus reads once and starts again.
export function pollWhileUsed(read: () => void, options: { every: number; idleAfter?: number; target: EventTarget; visible: () => boolean; now?: () => number }): () => void {
  const { every, idleAfter = idleAfterMs, target, visible, now = Date.now } = options;
  let used = now();
  let timer: ReturnType<typeof setInterval> | undefined;
  const stop = () => { clearInterval(timer); timer = undefined; };
  const start = () => {
    timer = setInterval(() => {
      if (now() - used >= idleAfter) stop();
      else if (visible()) read();
    }, every);
  };
  const touched = () => {
    const away = timer === undefined || now() - used >= idleAfter;
    used = now();
    if (!away) return;
    stop();
    start();
    read();
  };
  const events = ["pointerdown", "pointermove", "keydown", "wheel", "focus"];
  for (const name of events) target.addEventListener(name, touched, { capture: true, passive: true });
  start();
  return () => {
    stop();
    for (const name of events) target.removeEventListener(name, touched, { capture: true });
  };
}

// ---- Lines ---------------------------------------------------------------------

export const chartWidth = 300, chartHeight = 80;

// The lines of one chart in a 300 by 80 box, time from left to right and 0 at
// the bottom. A stretch nothing was measured in breaks the line.
export function chartLines(kind: "cpu" | "memory", series: ResourceSeries, range: Range, end: number, limit?: number) {
  const value = (p: ResourcePoint, which: "average" | "highest") => kind === "cpu" ? p[`cpu_percent_${which}`] : p[`memory_bytes_${which}`];
  const top = Math.max(limit ?? 0, ...series.points.map((p) => value(p, "highest") ?? 0), kind === "cpu" ? 10 : 1 << 20) * 1.05;
  const span = rangeWords[range].span * 1000, start = end - span, step = series.step_seconds * 1000;
  const y = (v: number) => Math.round((chartHeight - (v / top) * chartHeight) * 10) / 10;
  const path = (which: "average" | "highest") => {
    let d = "", last: number | undefined;
    for (const p of series.points) {
      const at = Date.parse(p.start), v = value(p, which);
      if (v === undefined || at + step < start || at > end) continue;
      // A point stands for its whole step, so one alone still shows.
      const from = Math.max(0, (at - start) / span * chartWidth), to = Math.min(chartWidth, (at + step - start) / span * chartWidth);
      const joined = last !== undefined && at - last <= step;
      d += `${joined ? "L" : "M"}${from.toFixed(1)} ${y(v)}L${to.toFixed(1)} ${y(v)}`;
      last = at;
    }
    return d;
  };
  return { average: path("average"), highest: path("highest"), limit: limit ? y(limit) : undefined };
}
