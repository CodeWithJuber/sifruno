import { formatBytes } from "./format";
import { SiteToolsApiError } from "./site-tools-api";
import { validAccountId } from "./websites-api";

// A website's disk use and traffic by day and by month: reading the server's
// answer (GET …/usage-history) and putting it into words and bars. The
// layout is websites/UsageHistorySection.tsx.

export interface UsageDay {
  date: string; // YYYY-MM-DD, on the server's clock
  disk_bytes: number;
  traffic_bytes?: number; // absent: not known
  part?: boolean; // not the whole day's: counting began during it, or again
  includes_earlier?: boolean; // the panel was off before: days before it are in it
}
export interface UsageMonth { month: string; highest_disk_bytes: number; traffic_bytes: number }
// since: the first day something is known of, also one before those listed.
export interface UsageHistory { today: string; since?: string; days: UsageDay[]; months: UsageMonth[] }
export type UsageRange = "days" | "months";

export const shownDays = 30, shownMonths = 12;
export const usageHistoryRoute = "GET /api/v1/websites/sites/{account_id}/usage-history";
export const usageHistoryFailed = "Disk use and traffic by day could not be loaded.";

// ---- Reading the server's answer ------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const whole = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const maybeFlag = (v: unknown) => v === undefined || typeof v === "boolean";
// A date of the calendar, as its moment in UTC; undefined when it is none.
function calendarDate(v: unknown, pattern: RegExp): number | undefined {
  if (typeof v !== "string" || !pattern.test(v)) return undefined;
  const at = Date.parse(v.length === 7 ? `${v}-01` : v);
  return Number.isNaN(at) || !new Date(at).toISOString().startsWith(v) ? undefined : at;
}
const dayPattern = /^\d{4}-\d{2}-\d{2}$/, monthPattern = /^\d{4}-\d{2}$/;

function parseDay(v: unknown): UsageDay | undefined {
  if (!object(v) || calendarDate(v.date, dayPattern) === undefined || !whole(v.disk_bytes) || (v.traffic_bytes !== undefined && !whole(v.traffic_bytes)) || !maybeFlag(v.part) || !maybeFlag(v.includes_earlier)) return undefined;
  return {
    date: v.date as string, disk_bytes: v.disk_bytes, ...(v.traffic_bytes !== undefined ? { traffic_bytes: v.traffic_bytes as number } : {}),
    ...(v.part ? { part: true } : {}), ...(v.includes_earlier ? { includes_earlier: true } : {}),
  };
}

function parseMonth(v: unknown): UsageMonth | undefined {
  if (!object(v) || calendarDate(v.month, monthPattern) === undefined || !whole(v.highest_disk_bytes) || !whole(v.traffic_bytes)) return undefined;
  return { month: v.month as string, highest_disk_bytes: v.highest_disk_bytes, traffic_bytes: v.traffic_bytes };
}

export function parseUsageHistory(v: unknown): UsageHistory | undefined {
  if (!object(v) || calendarDate(v.today, dayPattern) === undefined || (v.since !== undefined && calendarDate(v.since, dayPattern) === undefined) || !Array.isArray(v.days) || v.days.length > shownDays || !Array.isArray(v.months) || v.months.length > shownMonths) return undefined;
  const days = v.days.map(parseDay), months = v.months.map(parseMonth);
  if (days.some((d) => !d) || months.some((m) => !m)) return undefined;
  return { today: v.today as string, ...(v.since !== undefined ? { since: v.since as string } : {}), days: days as UsageDay[], months: months as UsageMonth[] };
}

const timeoutMs = 30_000;

export async function getUsageHistory(accountId: string, options: { signal?: AbortSignal } = {}): Promise<UsageHistory> {
  const url = `/api/v1/websites/sites/${accountId}/usage-history`, what = usageHistoryFailed;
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
    const history = parseUsageHistory(value);
    if (!history) throw new SiteToolsApiError(0, what, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `GET ${url}: response did not match the contract`, "Reload the page.");
    return history;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

// ---- Days and months as bars ------------------------------------------------------

// The server's dates are days of its calendar, so they are written as they
// are, whatever this browser's time zone.
const written = (at: number, options: Intl.DateTimeFormatOptions) => (globalThis.panelDate ?? String)(new Intl.DateTimeFormat(globalThis.panelLocale, { timeZone: "UTC", ...options }).format(at));

// One bar's place. disk and traffic undefined: nothing was written down.
export interface Slot { key: string; label: string; long: string; disk?: number; traffic?: number; note?: string }

const partNote = "not the whole day", earlierNote = "with days before it";

// The last 30 days or 12 months, oldest first, each with its place whether
// or not something was written down.
export function slots(history: UsageHistory, range: UsageRange): Slot[] {
  const today = Date.parse(history.today);
  if (range === "days") {
    const known = new Map(history.days.map((d) => [d.date, d]));
    return Array.from({ length: shownDays }, (_, i) => {
      const at = today - (shownDays - 1 - i) * 86_400_000, key = new Date(at).toISOString().slice(0, 10), day = known.get(key);
      return {
        key, label: written(at, { month: "short", day: "numeric" }), long: written(at, { dateStyle: "medium" }),
        ...(day ? { disk: day.disk_bytes } : {}), ...(day?.traffic_bytes !== undefined ? { traffic: day.traffic_bytes } : {}),
        ...(day?.traffic_bytes !== undefined && (day.part || day.includes_earlier) ? { note: day.part ? partNote : earlierNote } : {}),
      };
    });
  }
  const known = new Map(history.months.map((m) => [m.month, m]));
  const now = new Date(today);
  return Array.from({ length: shownMonths }, (_, i) => {
    const at = Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - (shownMonths - 1 - i), 1), key = new Date(at).toISOString().slice(0, 7), month = known.get(key);
    return { key, label: written(at, { month: "short", year: "numeric" }), long: written(at, { month: "long", year: "numeric" }), ...(month ? { disk: month.highest_disk_bytes, traffic: month.traffic_bytes } : {}) };
  });
}

export type Kind = "traffic" | "disk";

// The end of a chart's scale: the next round number of a unit.
const rounds = [1, 2, 3, 4, 5, 8, 10, 15, 20, 30, 40, 50, 80, 100, 150, 200, 300, 400, 500, 800];
export function scaleTop(bytes: number): number {
  let unit = 1024;
  while (bytes / unit > 800) unit *= 1024;
  return (rounds.find((n) => n * unit >= bytes) ?? 800) * unit;
}

export const chartTop = (list: readonly Slot[], kind: Kind) => scaleTop(Math.max(0, ...list.map((s) => s[kind] ?? 0)));

// ---- Words --------------------------------------------------------------------------

export const usageRanges: Record<UsageRange, { label: string; over: string; end: string; column: string }> = {
  days: { label: "30 days", over: "in the last 30 days", end: "Today", column: "Day" },
  months: { label: "12 months", over: "in the last 12 months", end: "This month", column: "Month" },
};

// What is beside a chart's name: the sum and the most for traffic, the
// newest and how it changed for disk use.
export function chartWords(list: readonly Slot[], kind: Kind, range: UsageRange): string {
  const known = list.filter((s) => s[kind] !== undefined) as (Slot & Required<Pick<Slot, Kind>>)[];
  const first = known[0], last = known.at(-1);
  if (!first || !last) return "Nothing recorded yet";
  const most = known.reduce((a, b) => b[kind] > a[kind] ? b : a);
  if (kind === "traffic") {
    const sum = known.reduce((n, s) => n + s.traffic, 0);
    // A day that stands for several says so, also as the highest.
    return known.length === 1 || sum === 0 ? `${formatBytes(sum)} in all` : `${formatBytes(sum)} in all, most ${formatBytes(most.traffic)} ${range === "days" ? "on" : "in"} ${most.label}${most.note === earlierNote ? ` (${earlierNote})` : ""}`;
  }
  if (range === "months") return known.length === 1 ? formatBytes(last.disk) : `Highest ${formatBytes(most.disk)} in ${most.label}`;
  if (known.length === 1) return formatBytes(last.disk);
  const grown = last.disk - first.disk;
  // What reads the same is no change.
  if (formatBytes(first.disk) === formatBytes(last.disk)) return `${formatBytes(last.disk)}, as on ${first.label}`;
  return `${formatBytes(last.disk)}, ${formatBytes(Math.abs(grown))} ${grown > 0 ? "more" : "less"} than on ${first.label}`;
}

// One bar in words.
export function slotWords(slot: Slot, kind: Kind): string {
  const value = slot[kind];
  return `${slot.label}: ${value === undefined ? "not recorded" : formatBytes(value)}${kind === "traffic" && slot.note ? `, ${slot.note}` : ""}`;
}

// The chart in a sentence, for a screen reader.
export const chartSentence = (list: readonly Slot[], kind: Kind, range: UsageRange) => `${kind === "traffic" ? "Traffic" : "Disk used"} ${usageRanges[range].over}: ${chartWords(list, kind, range)}.`;

// Said while the record does not yet reach back over the whole chart. Days
// missing for another reason, such as a panel that was off, are not that.
export function recordedSince(list: readonly Slot[], since: string | undefined): string {
  const first = list.findIndex((s) => since !== undefined && since.startsWith(s.key));
  return first > 0 ? `Recorded since ${list[first]!.long}.` : "";
}
