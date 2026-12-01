// A stand-in for the shared formatters root fixed in the "Reuse first"
// contract (web/src/lib/format.ts), which the foundation worker builds. The
// names and arguments are the contract's, so when it lands this file becomes
//   export { formatBytes, formatNumber, formatPercent, formatDateTime, formatDuration } from "@/lib/format";
// and then goes. Nothing outside the shell's files imports it.

const nbsp = "\u00a0";

// Binary units: "0 B", "512 B", "1.5 KiB", "64 MiB", "1.5 TiB".
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return `0${nbsp}B`;
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  const power = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)));
  return `${new Intl.NumberFormat(undefined, { maximumFractionDigits: power ? 1 : 0 }).format(bytes / 1024 ** power)}${nbsp}${units[power]}`;
}

// "12,345" in the browser's locale.
export function formatNumber(n: number): string {
  return new Intl.NumberFormat().format(n);
}

// 0.42 → "42%".
export function formatPercent(fraction: number, digits = 0): string {
  return new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: digits }).format(fraction);
}

// In the browser's zone and locale, with no hour12 override. One formatter
// per style, made once: making one is slow, and a list can hold 2000 dates.
const dateFormats: Partial<Record<"date" | "time" | "datetime", Intl.DateTimeFormat>> = {};
export function formatDateTime(value: string | Date, style: "date" | "time" | "datetime" = "datetime"): string {
  const date = typeof value === "string" ? new Date(value) : value;
  if (Number.isNaN(date.getTime())) return "an unknown time";
  dateFormats[style] ??= new Intl.DateTimeFormat(undefined, style === "date" ? { dateStyle: "medium" } : style === "time" ? { timeStyle: "short" } : { dateStyle: "medium", timeStyle: "short" });
  return dateFormats[style].format(date);
}

// "45 s", "2 min", "1 h 5 min", "3 d 4 h".
export function formatDuration(seconds: number): string {
  const unit = (value: number, name: "day" | "hour" | "minute" | "second") => new Intl.NumberFormat(undefined, { style: "unit", unit: name, unitDisplay: "short" }).format(value);
  const s = Math.max(0, Math.floor(seconds));
  const days = Math.floor(s / 86400), hours = Math.floor(s % 86400 / 3600), minutes = Math.floor(s % 3600 / 60);
  if (days) return hours ? `${unit(days, "day")} ${unit(hours, "hour")}` : unit(days, "day");
  if (hours) return minutes ? `${unit(hours, "hour")} ${unit(minutes, "minute")}` : unit(hours, "hour");
  if (minutes) return unit(minutes, "minute");
  return unit(s, "second");
}
