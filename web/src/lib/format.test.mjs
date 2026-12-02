// lib/format checks: every figure the panel shows. Numbers follow this
// process's locale (en-US in CI), so a decimal is built with Intl here too.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const format = await import(moduleURL(readFileSync(new URL("./format.ts", import.meta.url), "utf8")));
const nbsp = " ";
const decimal = (n) => new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 }).format(n);

test("bytes: binary units after a non-breaking space; unknown for a negative or not a number", () => {
  assert.equal(format.formatBytes(0), `0${nbsp}B`);
  assert.equal(format.formatBytes(1), `1${nbsp}B`);
  assert.equal(format.formatBytes(512), `512${nbsp}B`);
  assert.equal(format.formatBytes(1023), `${new Intl.NumberFormat().format(1023)}${nbsp}B`);
  assert.equal(format.formatBytes(1024), `1${nbsp}KiB`);
  assert.equal(format.formatBytes(1536), `${decimal(1.5)}${nbsp}KiB`);
  assert.equal(format.formatBytes(64 * 1024 ** 2), `64${nbsp}MiB`);
  assert.equal(format.formatBytes(1.5 * 1024 ** 4), `${decimal(1.5)}${nbsp}TiB`);
  assert.equal(format.formatBytes(2048 * 1024 ** 4), `${new Intl.NumberFormat().format(2048)}${nbsp}TiB`);
  assert.equal(format.formatBytes(-1), "Unknown size");
  assert.equal(format.formatBytes(Number.NaN), "Unknown size");
  assert.equal(format.formatBytes(Number.POSITIVE_INFINITY), "Unknown size");
});

test("numbers and percentages in the locale", () => {
  assert.equal(format.formatNumber(12345), new Intl.NumberFormat().format(12345));
  assert.equal(format.formatNumber(Number.NaN), "Unknown");
  assert.equal(format.formatPercent(0.42), new Intl.NumberFormat(undefined, { style: "percent" }).format(0.42));
  assert.match(format.formatPercent(0.42), /42/);
  assert.match(format.formatPercent(0.4256, 1), /42[.,]6/);
  assert.equal(format.formatPercent(Number.NaN), "Unknown");
});

// The browser's own zone's short name at a moment, as the panel names it.
const zoneName = (instant) => new Intl.DateTimeFormat(undefined, { hour: "numeric", timeZoneName: "short" }).formatToParts(new Date(instant)).find((p) => p.type === "timeZoneName").value;

test("a date and time in the browser's zone: Asia/Dubai and UTC", () => {
  const instant = "2026-11-23T22:31:04Z";
  const zone = process.env.TZ;
  try {
    process.env.TZ = "Asia/Dubai";
    assert.match(format.formatDateTime(instant), /24.*\b0?2[:.]31\b/);
    assert.match(format.formatDateTime(instant, "date"), /24/);
    assert.doesNotMatch(format.formatDateTime(instant, "date"), /31/);
    process.env.TZ = "UTC";
    assert.match(format.formatDateTime(instant), /23.*\b(22[:.]31|10[:.]31\s?PM)\b/);
    assert.match(format.formatDateTime(new Date(instant), "time"), /^(22[:.]31|10[:.]31\sPM)$/u);
  } finally {
    if (zone === undefined) delete process.env.TZ; else process.env.TZ = zone;
  }
  assert.equal(format.formatDateTime("not a date"), "Unknown time");
  assert.equal(format.formatDateTime("not a date", "auto", "UTC"), "Unknown time");
});

test("a server time is shown on the browser's clock; the zone is named where the server's clock differs", () => {
  const instant = "2026-11-23T22:31:04Z";
  const zone = process.env.TZ;
  try {
    // The browser and the server in Dubai: one clock, so no zone is named.
    process.env.TZ = "Asia/Dubai";
    const dubai = format.formatDateTime(instant, "datetime", "Asia/Dubai");
    assert.equal(dubai, format.formatDateTime(instant));
    assert.match(dubai, /24.*\b0?2[:.]31\b/);
    // The browser in Dubai, the server on UTC: Dubai's time, named.
    const named = format.formatDateTime(instant, "datetime", "UTC");
    assert.equal(named, `${format.formatDateTime(instant)} ${zoneName(instant)}`);
    assert.match(named, /24.*\b0?2[:.]31\b.+\S$/);
    // The browser on UTC, the server in Dubai: the browser's time, named UTC.
    process.env.TZ = "UTC";
    const utc = format.formatDateTime(instant, "datetime", "Asia/Dubai");
    assert.match(utc, /23.*\b(22[:.]31|10[:.]31\s?PM)\b/);
    assert.equal(utc, `${format.formatDateTime(instant)} ${zoneName(instant)}`);
    assert.match(format.formatDateTime(instant, "time", "Asia/Dubai"), /^(22[:.]31|10[:.]31\sPM) \S+$/u);
    assert.equal(format.formatDateTime(instant, "time", "UTC"), format.formatDateTime(instant, "time"));
    // A server zone that is empty or unknown here: the browser's, named.
    assert.equal(format.formatDateTime(instant, "datetime", ""), utc);
    assert.equal(format.formatDateTime(instant, "datetime", "Local"), utc);
    // No raw clock and no hour12 override: the locale's own formatter.
    assert.equal(format.formatDateTime(instant, "time"), new Intl.DateTimeFormat(undefined, { timeStyle: "short" }).format(new Date(instant)));
  } finally {
    if (zone === undefined) delete process.env.TZ; else process.env.TZ = zone;
  }
});

test("auto: the time alone today, the date as well on another day", () => {
  const now = new Date();
  const zone = process.env.TZ;
  try {
    for (const tz of ["Asia/Dubai", "UTC"]) {
      process.env.TZ = tz;
      assert.equal(format.formatDateTime(now, "auto"), format.formatDateTime(now, "time"), tz);
      const before = new Date(now.getTime() - 3 * 86_400_000);
      assert.equal(format.formatDateTime(before, "auto"), format.formatDateTime(before, "datetime"), tz);
    }
  } finally {
    if (zone === undefined) delete process.env.TZ; else process.env.TZ = zone;
  }
});

test("relative times: ago, in, now", () => {
  const now = new Date("2026-12-01T12:00:00Z");
  const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  assert.equal(format.formatRelative("2026-12-01T11:55:00Z", now), rtf.format(-5, "minute"));
  assert.equal(format.formatRelative("2026-12-03T12:00:00Z", now), rtf.format(2, "day"));
  assert.equal(format.formatRelative(now, now), rtf.format(0, "second"));
  assert.equal(format.formatRelative("2026-11-30T12:00:00Z", now), rtf.format(-1, "day"));
  assert.equal(format.formatRelative("nope", now), "Unknown time");
});

test("durations: singular and plural values, the two largest units", () => {
  assert.equal(format.formatDuration(0), `0${nbsp}s`);
  assert.equal(format.formatDuration(1), `1${nbsp}s`);
  assert.equal(format.formatDuration(45), `45${nbsp}s`);
  assert.equal(format.formatDuration(60), `1${nbsp}min`);
  assert.equal(format.formatDuration(120), `2${nbsp}min`);
  assert.equal(format.formatDuration(90), `1${nbsp}min 30${nbsp}s`);
  assert.equal(format.formatDuration(3900), `1${nbsp}h 5${nbsp}min`);
  assert.equal(format.formatDuration(7200), `2${nbsp}h`);
  assert.equal(format.formatDuration(86400 + 4 * 3600 + 59), `1${nbsp}d 4${nbsp}h`);
  assert.equal(format.formatDuration(-5), "Unknown");
  assert.equal(format.formatDuration(Number.NaN), "Unknown");
});

test("a 2000-row list builds a few formatters, not one per figure", () => {
  // Count every Intl formatter built while 2000 rows are formatted.
  const built = { number: 0, date: 0, relative: 0 };
  const counted = (Base, kind) => new Proxy(Base, { construct(target, args) { built[kind] += 1; return Reflect.construct(target, args); } });
  const saved = { NumberFormat: Intl.NumberFormat, DateTimeFormat: Intl.DateTimeFormat, RelativeTimeFormat: Intl.RelativeTimeFormat };
  Intl.NumberFormat = counted(saved.NumberFormat, "number");
  Intl.DateTimeFormat = counted(saved.DateTimeFormat, "date");
  Intl.RelativeTimeFormat = counted(saved.RelativeTimeFormat, "relative");
  try {
    const now = new Date("2026-12-02T08:00:00Z");
    for (let i = 0; i < 2000; i++) {
      const when = new Date(now.getTime() - i * 3_600_000);
      format.formatBytes(i * 8_191_000);
      format.formatNumber(i);
      format.formatPercent(i / 2000, 1);
      format.formatDateTime(when);
      format.formatDateTime(when, "date");
      format.formatDateTime(when, "time", "Asia/Dubai");
      format.formatDateTime(when, "datetime", "Local");
      format.formatRelative(when, now);
      format.formatDuration(i * 37);
    }
  } finally {
    Object.assign(Intl, saved);
  }
  assert.ok(built.number <= 4, `${built.number} number formatters for 2000 rows`);
  // Three styles, the wall clock here and in two server zones (one this
  // runtime does not know), and the zone's name.
  assert.ok(built.date <= 7, `${built.date} date formatters for 2000 rows`);
  assert.ok(built.relative <= 1, `${built.relative} relative-time formatters for 2000 rows`);
});

test("cached formatters follow the browser's zone and a named zone, each kept apart", () => {
  const instant = "2026-11-23T22:31:04Z";
  const zone = process.env.TZ;
  try {
    // The same calls in turn, so a formatter kept for one zone would show
    // in the other's answer.
    for (let round = 0; round < 2; round++) {
      process.env.TZ = "Asia/Dubai";
      assert.match(format.formatDateTime(instant), /24.*\b0?2[:.]31\b/);
      assert.equal(format.formatDateTime(instant, "time", "Asia/Dubai"), format.formatDateTime(instant, "time"));
      process.env.TZ = "UTC";
      assert.match(format.formatDateTime(instant), /23.*\b(22[:.]31|10[:.]31\s?PM)\b/);
      assert.match(format.formatDateTime(instant, "time", "Asia/Dubai"), /\b(22[:.]31|10[:.]31\s?PM)\b \S+$/);
      assert.equal(format.formatDateTime(instant, "time", "UTC"), format.formatDateTime(instant, "time"));
      assert.match(format.formatDateTime(instant, "time", "Local"), /\b(22[:.]31|10[:.]31\s?PM)\b \S+$/);
    }
  } finally {
    if (zone === undefined) delete process.env.TZ; else process.env.TZ = zone;
  }
});
