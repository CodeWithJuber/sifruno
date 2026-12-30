// CPU and memory use client checks with synthetic answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const load = (name, imports = {}) => {
  let source = readFileSync(new URL(`./${name}.ts`, import.meta.url), "utf8");
  for (const [from, to] of Object.entries(imports)) source = source.replaceAll(`"./${from}"`, JSON.stringify(to));
  return moduleURL(source);
};
const sitesURL = load("sites-api");
const formatURL = load("format");
const websitesURL = load("websites-api", { "sites-api": sitesURL });
const toolsURL = load("site-tools-api", { "sites-api": sitesURL, "websites-api": websitesURL, format: formatURL });
const lib = await import(load("resource-use", { "site-tools-api": toolsURL, "websites-api": websitesURL }));

const id = "0123456789abcdef0123456789abcdef";
const end = Date.parse("2026-12-26T12:00:00Z");
const point = (minutesAgo, change = {}) => ({
  start: new Date(end - minutesAgo * 60_000).toISOString(), cpu_percent_average: 20, cpu_percent_highest: 40,
  memory_bytes_average: 100 << 20, memory_bytes_highest: 200 << 20, held_back_seconds: 0, oom_kills: 0, server_oom_kills: 0, ...change,
});
const series = (points = [], change = {}) => ({ step_seconds: 300, points, held_back_seconds: 0, oom_kills: 0, server_oom_kills: 0, ...change });
const answer = (change = {}) => ({
  available: true, server_time: "2026-12-26T12:00:00Z", cpu_limit_percent: 100, memory_limit_bytes: 1 << 30, process_limit: 100,
  now: { at: "2026-12-26T12:00:00Z", running: true, cpu_percent: 40, memory_bytes: 310 << 20, cache_bytes: 0, processes: 5, held_back: false },
  day: series([point(5)]), week: series([], { step_seconds: 3600 }), ...change,
});

test("an answer is read whole or not at all", () => {
  assert.equal(lib.parseResourceUse(answer()).now.cpu_percent, 40);
  const bare = lib.parseResourceUse(answer({ now: undefined, cpu_limit_percent: undefined, memory_limit_bytes: undefined }));
  assert.equal(bare.now, undefined);
  assert.equal(bare.cpu_limit_percent, undefined);
  for (const bad of [
    null, [], answer({ available: "yes" }), answer({ server_time: undefined }), answer({ day: undefined }), answer({ day: series([point(5, { memory_bytes_average: -1 })]) }),
    answer({ day: series([point(5, { start: "soon" })]) }), answer({ day: series(Array(289).fill(point(5))) }),
    answer({ now: { ...answer().now, processes: 1.5 } }), answer({ now: { ...answer().now, cpu_percent: "40" } }),
  ]) assert.equal(lib.parseResourceUse(bad), undefined);
});

test("use and limit in words", () => {
  assert.equal(lib.cpuText(40, 100), "0.4 of 1 CPU");
  assert.equal(lib.cpuText(0, 100), "0 of 1 CPU");
  assert.equal(lib.cpuText(0.5, 100), "less than 0.01 of 1 CPU");
  assert.equal(lib.cpuText(2, 50), "0.02 of 0.5 CPU");
  assert.equal(lib.cpuText(150, 200), "1.5 of 2 CPUs");
  // Limits that are no tenth of a CPU.
  assert.equal(lib.cpuText(25, 25), "0.25 of 0.25 CPU");
  assert.equal(lib.cpuText(75, 75), "0.75 of 0.75 CPU");
  assert.equal(lib.cpuText(125, 125), "1.25 of 1.25 CPUs");
  assert.match(lib.chartSentence("cpu", series([point(5)]), "day", 125), /The limit is 1\.25 CPUs\./);
  assert.equal(lib.cpuText(40), "0.4 CPU");
  assert.equal(lib.memoryOf(310 * 1024 * 1024, 1 << 30), "310 MB of 1 GB");
  assert.equal(lib.memoryOf(0), "0 MB");
  assert.equal(lib.memoryText(1536 * 1024 * 1024), "1.5 GB");
  assert.equal(lib.memoryText(1000), "less than 1 MB");
  const use = lib.parseResourceUse(answer());
  assert.equal(lib.memoryNear(use), false);
  assert.equal(lib.memoryNear({ ...use, now: { ...use.now, memory_bytes: 1000 << 20 } }), true);
  assert.equal(lib.memoryNear({ ...use, memory_limit_bytes: undefined }), false);
});

const parsed = (change) => lib.parseResourceUse(answer(change));
const admin = { restricted: false, host: "your host" }, customer = { restricted: true, host: "your host" };

test("what a limit did lately, and what to do", () => {
  assert.deepEqual(lib.limitEvents(parsed(), "day"), []);
  // Under a minute of being held back is not worth a warning.
  assert.deepEqual(lib.limitEvents(parsed({ day: series([], { held_back_seconds: 59 }) }), "day"), []);
  const day = series([point(5, { held_back_seconds: 90, oom_kills: 3 })], { held_back_seconds: 90, oom_kills: 3 });
  const events = lib.limitEvents(parsed({ day }), "day");
  assert.deepEqual(events.map((e) => [e.id, e.recent]), [["cpu", true], ["memory", true]]);
  assert.match(events[0].text, /^Held back by its CPU limit for about 2 minutes in the last day\./);
  assert.match(events[1].text, /stopped 3 processes in the last day because the website was out of memory\./);
  assert.deepEqual(lib.nextSteps(events, admin), [{ limits: true, text: "Raise the CPU and memory limit under Settings, or put the website on a larger plan." }]);
  assert.deepEqual(lib.nextSteps(events, customer), [{ limits: true, text: "Ask your host for a larger plan." }]);
});

test("an old event is not judged against today's limit", () => {
  const old = series([point(300, { held_back_seconds: 600, oom_kills: 1 })], { held_back_seconds: 600, oom_kills: 1 });
  const events = lib.limitEvents(parsed({ day: old }), "day");
  assert.ok(events.every((e) => !e.recent && /limit it had then/.test(e.text)));
  assert.deepEqual(lib.nextSteps(events, admin), []);
  // Held back at this very reading: it is today's limit.
  const held = lib.limitEvents(parsed({ day: old, now: { ...answer().now, held_back: true } }), "day");
  assert.equal(held[0].recent, true);
  assert.equal(held[1].recent, false);
});

test("a server short of memory is not the website's limit", () => {
  const day = series([point(5, { server_oom_kills: 2 })], { server_oom_kills: 2 });
  const events = lib.limitEvents(parsed({ day }), "day");
  assert.deepEqual(events.map((e) => e.id), ["server"]);
  assert.match(events[0].text, /2 processes of this website were stopped in the last day because the server itself ran out of memory/);
  assert.match(lib.nextSteps(events, admin)[0].text, /server is short of memory/);
  assert.match(lib.nextSteps(events, customer)[0].text, /^Tell your host/);
  assert.equal(lib.nextSteps(events, admin)[0].limits, false);
});

test("the last reading, when there is no current one", () => {
  assert.equal(lib.lastReading(parsed({ day: series() })), undefined);
  assert.equal(lib.lastReading(parsed({ day: series([point(60)]) })).getTime(), end - 55 * 60_000);
  // Only older points are left, and the newest step is not over yet.
  assert.equal(lib.lastReading(parsed({ day: series(), week: series([point(2000)], { step_seconds: 3600 }) })).getTime(), end - 1940 * 60_000);
  assert.equal(lib.lastReading(parsed({ day: series([point(1)]) })).getTime(), end);
});

test("a page nobody is at stops asking, and asks once on return", (t) => {
  t.mock.timers.enable({ apis: ["setInterval"] });
  let now = 0, reads = 0, visible = true;
  const target = new EventTarget();
  const stop = lib.pollWhileUsed(() => { reads += 1; }, { every: 60_000, target, visible: () => visible, now: () => now });
  const minutes = (n) => { for (let i = 0; i < n; i++) { now += 60_000; t.mock.timers.tick(60_000); } };
  minutes(5);
  assert.equal(reads, 5);
  target.dispatchEvent(new Event("keydown"));
  assert.equal(reads, 5, "no extra read while in use");
  minutes(60);
  assert.equal(reads, 14, "nine more, then quiet");
  target.dispatchEvent(new Event("pointerdown"));
  assert.equal(reads, 15);
  minutes(1);
  assert.equal(reads, 16);
  visible = false;
  minutes(2);
  assert.equal(reads, 16);
  stop();
  visible = true;
  minutes(2);
  target.dispatchEvent(new Event("focus"));
  assert.equal(reads, 16);
});

test("a chart in a sentence", () => {
  const two = series([point(10), point(5, { cpu_percent_average: 60, cpu_percent_highest: 100 })]);
  assert.equal(lib.chartSentence("cpu", two, "day", 100), "CPU in the last day: 0.4 CPU on average, 1 CPU at most. The limit is 1 CPU.");
  assert.equal(lib.chartSentence("memory", two, "day"), "Memory in the last day: 100 MB on average, 200 MB at most. No limit is set.");
  assert.equal(lib.chartSentence("cpu", series(), "week", 100), "CPU: nothing was measured in the last 7 days yet.");
  assert.equal(lib.chartFigures("cpu", two), "Average 0.4 CPU, highest 1 CPU");
  assert.equal(lib.chartFigures("memory", two), "Average 100 MB, highest 200 MB");
  assert.equal(lib.chartFigures("memory", series()), "Nothing measured yet");
  const first = series([point(5, { cpu_percent_average: undefined, cpu_percent_highest: undefined })]);
  assert.equal(lib.chartSentence("cpu", first, "day"), "CPU: nothing was measured in the last day yet.");
});

test("the numbers, an hour or a day a row, newest first", () => {
  const points = series([point(125), point(120), point(5, { held_back_seconds: 130, oom_kills: 1, cpu_percent_highest: 90 })]);
  const hours = lib.tableRows(points, "day");
  assert.ok(hours.length >= 2 && hours.length <= 3);
  assert.ok(hours[0].at > hours[1].at);
  assert.equal(hours[0].cpuHighest, 90);
  assert.equal(hours[0].heldSeconds, 130);
  assert.equal(hours[0].oomKills, 1);
  assert.equal(lib.rowEvents(hours[0]), "held back 2 min, 1 stopped at the memory limit");
  assert.equal(lib.rowEvents({ ...hours[0], heldSeconds: 0, oomKills: 0 }), "Nothing recorded");
  assert.equal(lib.rowEvents({ ...hours[0], heldSeconds: 9, oomKills: 0 }), "held back less than 1 min");
  assert.ok(lib.tableRows(points, "week").length <= 2);
});

test("lines break where nothing was measured, and stay in the box", () => {
  const lines = lib.chartLines("cpu", series([point(60), point(55), point(10)]), "day", end, 100);
  assert.equal(lines.average.split("M").length - 1, 2);
  assert.ok(lines.limit > 0 && lines.limit < lib.chartHeight);
  for (const [, x, y] of lines.highest.matchAll(/[ML]([\d.]+) ([\d.]+)/g)) {
    assert.ok(Number(x) >= 0 && Number(x) <= lib.chartWidth && Number(y) >= 0 && Number(y) <= lib.chartHeight);
  }
  // Older than the range: not drawn. No limit: no line for it.
  const old = lib.chartLines("memory", series([point(2000)]), "day", end);
  assert.equal(old.average, "");
  assert.equal(old.limit, undefined);
});

test("asking", async () => {
  const original = globalThis.fetch;
  let asked;
  try {
    globalThis.fetch = async (url) => { asked = url; return new Response(JSON.stringify(answer()), { status: 200 }); };
    assert.equal((await lib.getResourceUse(id)).process_limit, 100);
    assert.equal(asked, `/api/v1/websites/sites/${id}/resource-use`);
    globalThis.fetch = async () => new Response(JSON.stringify({ detail: "This panel does not measure it." }), { status: 503 });
    await assert.rejects(lib.getResourceUse(id), (e) => e.why === "This panel does not measure it." && e.status === 503 && e.next.length > 0);
    globalThis.fetch = async () => new Response("{}", { status: 200 });
    await assert.rejects(lib.getResourceUse(id), /could not be loaded/);
    globalThis.fetch = async () => { throw new Error("no"); };
    await assert.rejects(lib.getResourceUse(id), (e) => e.why === "The panel could not reach its server.");
    await assert.rejects(lib.getResourceUse("../x"), (e) => e.status === 404);
  } finally { globalThis.fetch = original; }
});
