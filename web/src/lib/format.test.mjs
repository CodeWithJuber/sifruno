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
  // A named zone wins over the browser's and is named; an unknown one says so.
  assert.match(format.formatDateTime(instant, "datetime", "Asia/Dubai"), /24.*\b0?2[:.]31\b.*\(Asia\/Dubai\)$/);
  assert.match(format.formatDateTime(instant, "datetime", "Local"), /\(this browser's time\)$/);
  assert.equal(format.formatDateTime("not a date"), "Unknown time");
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
