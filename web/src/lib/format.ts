// Every figure the panel shows: bytes, numbers, percentages, dates, relative
// times and durations, in the browser's locale through Intl, with a
// non-breaking space between a number and its unit so the two never part at
// a line end. Screens call these; they never format a figure themselves
// (docs/design-system.md, "Figures"). An input that is not a finite number,
// or a date that does not parse, reads "Unknown …" instead of NaN.

const nbsp = " ";
const binaryUnits = ["B", "KiB", "MiB", "GiB", "TiB"] as const;

// Binary units, 1024 bytes to a KiB: "0 B", "512 B", "1.5 KiB", "64 MiB",
// "1.5 TiB". One decimal under 10 of a unit, none from 10 up; bytes are
// whole. Above 1024 TiB the count stays in TiB.
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return "Unknown size";
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < binaryUnits.length - 1) { value /= 1024; unit += 1; }
  const digits = unit === 0 || value >= 10 ? 0 : 1;
  return `${new Intl.NumberFormat(undefined, { maximumFractionDigits: digits }).format(value)}${nbsp}${binaryUnits[unit]}`;
}

// "12,345" in the browser's locale.
export function formatNumber(n: number): string {
  if (!Number.isFinite(n)) return "Unknown";
  return new Intl.NumberFormat().format(n);
}

// A fraction as a percentage: 0.42 → "42%"; digits sets the decimals shown
// (at most; trailing zeros are dropped).
export function formatPercent(fraction: number, digits = 0): string {
  if (!Number.isFinite(fraction)) return "Unknown";
  return new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: digits }).format(fraction);
}

const dateStyles = {
  date: { dateStyle: "medium" },
  time: { timeStyle: "short" },
  datetime: { dateStyle: "medium", timeStyle: "short" },
} as const satisfies Record<string, Intl.DateTimeFormatOptions>;

function validZone(timeZone: string): boolean {
  try { new Intl.DateTimeFormat(undefined, { timeZone }); return true; } catch { return false; }
}

// A date and time in the browser's zone and locale, its 12- or 24-hour clock
// as the locale has it. timeZone (an addition to the contract, for the
// backup schedule's times) shows the time in that IANA zone and names it:
// "24 Nov 2026, 02:31 (Asia/Dubai)"; a zone the browser does not know
// falls back to the browser's own and says so.
export function formatDateTime(value: string | Date, style: "date" | "time" | "datetime" = "datetime", timeZone?: string): string {
  const when = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(when.getTime())) return "Unknown time";
  if (timeZone === undefined) return new Intl.DateTimeFormat(undefined, dateStyles[style]).format(when);
  if (timeZone && validZone(timeZone)) return `${new Intl.DateTimeFormat(undefined, { ...dateStyles[style], timeZone }).format(when)} (${timeZone})`;
  return `${new Intl.DateTimeFormat(undefined, dateStyles[style]).format(when)} (this browser's time)`;
}

const relativeSteps: [Intl.RelativeTimeFormatUnit, number][] = [
  ["second", 60], ["minute", 60], ["hour", 24], ["day", 7], ["week", 4.35], ["month", 12], ["year", Infinity],
];

// "5 minutes ago", "in 2 days", "now", against now (default: this moment).
export function formatRelative(value: string | Date, now: Date = new Date()): string {
  const when = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(when.getTime()) || Number.isNaN(now.getTime())) return "Unknown time";
  let amount = (when.getTime() - now.getTime()) / 1000;
  const format = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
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
  const number = new Intl.NumberFormat();
  for (const [unit, size] of durationUnits) {
    const count = Math.floor(rest / size);
    rest -= count * size;
    if (count > 0 || (unit === "s" && parts.length === 0)) parts.push(`${number.format(count)}${nbsp}${unit}`);
    if (parts.length === 2) break;
  }
  return parts.join(" ");
}
