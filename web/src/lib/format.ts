// Every figure the panel shows: bytes, numbers, percentages, dates, relative
// times and durations, in the browser's locale through Intl (or the one the
// panel's language sets, globalThis.panelLocale in vite-env.d.ts), with a
// non-breaking space between a number and its unit so the two never part at
// a line end. Screens call these; they never format a figure themselves
// (docs/design-system.md, "Figures"). An input that is not a finite number,
// or a date that does not parse, reads "Unknown …" instead of NaN.

const nbsp = " ";
const byteUnits = ["B", "KB", "MB", "GB", "TB"] as const;

// Building an Intl formatter costs far more than using one (about 90 µs for
// a date format against 2 µs to format with it), so each is built once per
// locale, options and time zone and kept: a 2000-row list builds a handful,
// not one per figure. The browser's own zone is in the key as its offsets
// from UTC in January and July, which are cheap to read and change with the
// zone (a laptop that travels, a test that sets TZ).
type Formatter = Intl.NumberFormat | Intl.DateTimeFormat | Intl.RelativeTimeFormat;
const formatters = new Map<string, Formatter | null>();
const january = new Date(Date.UTC(2026, 0, 1));
const july = new Date(Date.UTC(2026, 6, 1));

function kept(kind: string, options: object, build: () => Formatter | null): Formatter | null {
  const locale = globalThis.panelLocale ?? (typeof navigator === "undefined" ? "" : navigator.language);
  const key = `${kind} ${locale} ${january.getTimezoneOffset()},${july.getTimezoneOffset()} ${JSON.stringify(options)}`;
  if (!formatters.has(key)) {
    // Dozens at most in use; the bound only stops a stream of new zones
    // from growing it without end.
    if (formatters.size >= 256) formatters.clear();
    formatters.set(key, build());
  }
  return formatters.get(key) ?? null;
}

const numberFormat = (options: Intl.NumberFormatOptions = {}) =>
  kept("number", options, () => new Intl.NumberFormat(globalThis.panelLocale, options)) as Intl.NumberFormat;

// null: a zone this browser does not know, kept so it is not tried again
// for every row.
const dateFormat = (options: Intl.DateTimeFormatOptions) =>
  kept("date", options, () => {
    try { return new Intl.DateTimeFormat(globalThis.panelLocale, options); } catch { return null; }
  }) as Intl.DateTimeFormat | null;

// The names people know, at 1024 bytes to a KB, as hosting plans, cPanel and
// PHP count them: "0 B", "512 B", "1.5 KB", "64 MB", "1.5 TB". One decimal
// under 10 of a unit, none from 10 up; bytes are whole. Above 1024 TB the
// count stays in TB.
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return "Unknown size";
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < byteUnits.length - 1) { value /= 1024; unit += 1; }
  const digits = unit === 0 || value >= 10 ? 0 : 1;
  return `${numberFormat({ maximumFractionDigits: digits }).format(value)}${nbsp}${byteUnits[unit]}`;
}

// "12,345" in the browser's locale.
export function formatNumber(n: number): string {
  if (!Number.isFinite(n)) return "Unknown";
  return numberFormat().format(n);
}

// A fraction as a percentage: 0.42 → "42%"; digits sets the decimals shown
// (at most; trailing zeros are dropped).
export function formatPercent(fraction: number, digits = 0): string {
  if (!Number.isFinite(fraction)) return "Unknown";
  return numberFormat({ style: "percent", maximumFractionDigits: digits }).format(fraction);
}

const dateStyles = {
  date: { dateStyle: "medium" },
  time: { timeStyle: "short" },
  datetime: { dateStyle: "medium", timeStyle: "short" },
} as const satisfies Record<string, Intl.DateTimeFormatOptions>;

// The wall clock at a moment, to tell whether two zones show the same time.
const wallClock = { year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", hourCycle: "h23" } as const satisfies Intl.DateTimeFormatOptions;

// The panel's one rule for times. A time from the server is a moment (RFC
// 3339 with its offset), and the panel shows it on the reader's own clock:
// the browser's time zone and locale, with the 12- or 24-hour clock the
// locale has. The zone is not named, because it is the reader's own,
// except where another clock is in view: the caller passes the server's
// zone (backups run on the server's clock, "Every night at 02:30,
// Asia/Dubai"), and when that zone shows another time at that moment, the
// browser's zone is named after the time ("23 Nov 2026, 22:31 UTC"), so it
// is not read as the server's. A server zone that is empty, or that this
// browser does not know, names the browser's zone too.
//
// style "auto" is the time alone when the moment is today on the reader's
// clock, and the date and the time otherwise: a time of another day never
// passes for today's.
export function formatDateTime(value: string | Date, style: "date" | "time" | "datetime" | "auto" = "datetime", serverZone?: string): string {
  const when = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(when.getTime())) return "Unknown time";
  const shown = style === "auto" ? (sameDay(when, new Date()) ? "time" : "datetime") : style;
  // The browser's own zone needs no timeZone option, so its format is never null.
  const text = (dateFormat(dateStyles[shown]) as Intl.DateTimeFormat).format(when);
  if (serverZone === undefined || sameClock(when, serverZone)) return apart(text);
  const zone = (dateFormat({ hour: "numeric", timeZoneName: "short" }) as Intl.DateTimeFormat).formatToParts(when).find((part) => part.type === "timeZoneName")?.value;
  return apart(zone ? `${text} ${zone}` : text);
}

const apart = (written: string) => (globalThis.panelDate ?? String)(written);

function sameDay(a: Date, b: Date): boolean {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
}

// Whether the server's zone shows the same wall-clock time as the
// browser's at this moment; false for an empty or unknown zone.
function sameClock(when: Date, serverZone: string): boolean {
  const there = serverZone ? dateFormat({ ...wallClock, timeZone: serverZone }) : null;
  return there !== null && there.format(when) === (dateFormat(wallClock) as Intl.DateTimeFormat).format(when);
}

const relativeSteps: [Intl.RelativeTimeFormatUnit, number][] = [
  ["second", 60], ["minute", 60], ["hour", 24], ["day", 7], ["week", 4.35], ["month", 12], ["year", Infinity],
];

// "5 minutes ago", "in 2 days", "now", against now (default: this moment).
export function formatRelative(value: string | Date, now: Date = new Date()): string {
  const when = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(when.getTime()) || Number.isNaN(now.getTime())) return "Unknown time";
  let amount = (when.getTime() - now.getTime()) / 1000;
  const format = kept("relative", { numeric: "auto" }, () => new Intl.RelativeTimeFormat(globalThis.panelLocale, { numeric: "auto" })) as Intl.RelativeTimeFormat;
  for (const [unit, size] of relativeSteps) {
    if (Math.abs(amount) < size) return format.format(Math.round(amount), unit);
    amount /= size;
  }
  return format.format(Math.round(amount), "year");
}

const durationUnits: [string, number][] = [["d", 86400], ["h", 3600], ["min", 60], ["s", 1]];

// A length of time in its two largest units: "45 s", "2 min", "1 min 30 s",
// "1 h 5 min", "3 d 4 h". Seconds are rounded; 0 reads "0 s".
export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "Unknown";
  let rest = Math.round(seconds);
  const parts: string[] = [];
  const number = numberFormat();
  for (const [unit, size] of durationUnits) {
    const count = Math.floor(rest / size);
    rest -= count * size;
    if (count > 0 || (unit === "s" && parts.length === 0)) parts.push(`${number.format(count)}${nbsp}${unit}`);
    if (parts.length === 2) break;
  }
  return parts.join(" ");
}
