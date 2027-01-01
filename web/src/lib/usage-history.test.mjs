// Disk and traffic by day and by month: client checks with synthetic answers; no server or state.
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
const lib = await import(load("usage-history", { "site-tools-api": toolsURL, "websites-api": websitesURL, format: formatURL }));

const id = "0123456789abcdef0123456789abcdef";
const MB = 1 << 20, GB = 1 << 30;
const day = (date, change = {}) => ({ date, disk_bytes: 100 * MB, traffic_bytes: 5 * MB, ...change });
const month = (name, change = {}) => ({ month: name, highest_disk_bytes: 200 * MB, traffic_bytes: GB, ...change });
const answer = (change = {}) => ({ today: "2027-01-02", days: [day("2026-12-31"), day("2027-01-02")], months: [month("2026-12"), month("2027-01")], ...change });
// The units stand after a space that does not break.
const plain = (text) => text.replace(/\u00a0|\u202f/g, " ");

test("the answer is read strictly", () => {
  assert.deepEqual(lib.parseUsageHistory({ $schema: "x", ...answer() }), answer());
  const flagged = answer({ days: [{ date: "2027-01-02", disk_bytes: 0, part: true }] });
  assert.deepEqual(lib.parseUsageHistory(flagged), flagged);
  assert.deepEqual(lib.parseUsageHistory(answer({ days: [], months: [] })), answer({ days: [], months: [] }));
  assert.deepEqual(lib.parseUsageHistory(answer({ since: "2026-12-31" })), answer({ since: "2026-12-31" }));
  for (const bad of [null, {}, answer({ since: "2026-12" }), answer({ since: null }), answer({ today: "2027-02-30" }), answer({ today: "today" }), answer({ days: null }), answer({ months: null }), answer({ days: [day("2027-1-2")] }),
    answer({ days: [day("2027-01-01", { disk_bytes: -1 })] }), answer({ days: [day("2027-01-01", { traffic_bytes: "5" })] }), answer({ days: [day("2027-01-01", { part: 1 })] }),
    answer({ months: [month("2027-13")] }), answer({ months: [month("2027-01", { traffic_bytes: 1.5 })] }), answer({ days: Array.from({ length: 31 }, () => day("2027-01-01")) }),
    answer({ months: Array.from({ length: 13 }, () => month("2027-01")) })]) assert.equal(lib.parseUsageHistory(bad), undefined, JSON.stringify(bad)?.slice(0, 120));
});

test("every day and month has its place, on the server's calendar", () => {
  const days = lib.slots(answer({ days: [day("2026-12-31", { includes_earlier: true }), { date: "2027-01-01", disk_bytes: MB, part: true }, day("2027-01-02", { part: true })] }), "days");
  assert.equal(days.length, 30);
  assert.deepEqual([days[0].key, days.at(-1).key], ["2026-12-04", "2027-01-02"]);
  assert.deepEqual(days.slice(-4).map((s) => [s.key, s.disk, s.traffic, s.note]), [
    ["2026-12-30", undefined, undefined, undefined], ["2026-12-31", 100 * MB, 5 * MB, "with days before it"],
    ["2027-01-01", MB, undefined, undefined], ["2027-01-02", 100 * MB, 5 * MB, "not the whole day"],
  ]);
  const months = lib.slots(answer({ today: "2027-03-31" }), "months");
  assert.deepEqual(months.map((s) => s.key), ["2026-04", "2026-05", "2026-06", "2026-07", "2026-08", "2026-09", "2026-10", "2026-11", "2026-12", "2027-01", "2027-02", "2027-03"]);
  assert.deepEqual(months.filter((s) => s.disk !== undefined).map((s) => [s.key, s.disk, s.traffic]), [["2026-12", 200 * MB, GB], ["2027-01", 200 * MB, GB]]);
  // A day keeps its name whatever this browser's time zone.
  assert.match(lib.slots(answer(), "days").at(-1).long, /2/);
  assert.match(lib.slots(answer(), "months").at(-1).label, /2027/);
});

test("a chart ends at a round number", () => {
  for (const [bytes, top] of [[0, 1024], [1, 1024], [700 * MB, 800 * MB], [800 * MB, 800 * MB], [801 * MB, GB], [GB + 1, 2 * GB], [2.9 * GB, 3 * GB], [900 * GB, 1024 * GB]]) assert.equal(lib.scaleTop(bytes), top, String(bytes));
  assert.equal(lib.chartTop(lib.slots(answer(), "days"), "traffic"), 5 * MB);
});

test("the words beside a chart, and for a screen reader", () => {
  const words = (change, kind, range = "days") => plain(lib.chartWords(lib.slots(answer(change), range), kind, range));
  assert.equal(words({ days: [] }, "traffic"), "Nothing recorded yet");
  assert.equal(words({ days: [day("2027-01-02")] }, "traffic"), "5 MB in all");
  assert.equal(words({ days: [day("2027-01-02")] }, "disk"), "100 MB");
  assert.equal(words({ days: [day("2026-12-31", { traffic_bytes: 0 }), day("2027-01-02", { traffic_bytes: 0 })] }, "traffic"), "0 B in all");
  const labels = Object.fromEntries(lib.slots(answer(), "days").map((s) => [s.key, s.label]));
  assert.equal(words({ days: [day("2026-12-31", { traffic_bytes: 9 * MB }), day("2027-01-02")] }, "traffic"), `14 MB in all, most 9 MB on ${labels["2026-12-31"]}`);
  assert.equal(words({ days: [day("2026-12-31"), day("2027-01-02", { disk_bytes: 150 * MB })] }, "disk"), `150 MB, 50 MB more than on ${labels["2026-12-31"]}`);
  assert.equal(words({ days: [day("2026-12-31"), day("2027-01-02", { disk_bytes: 60 * MB })] }, "disk"), `60 MB, 40 MB less than on ${labels["2026-12-31"]}`);
  assert.equal(words({ days: [day("2026-12-31"), day("2027-01-02", { disk_bytes: 100 * MB + 9 })] }, "disk"), `100 MB, as on ${labels["2026-12-31"]}`);
  // Less than a hundredth, and still another number in the table.
  assert.equal(words({ days: [day("2026-12-31", { disk_bytes: 1000 * GB }), day("2027-01-02", { disk_bytes: 991 * GB })] }, "disk"), `991 GB, 9 GB less than on ${labels["2026-12-31"]}`);
  // The highest day stands for several.
  assert.equal(words({ days: [day("2026-12-31", { traffic_bytes: 9 * MB, includes_earlier: true }), day("2027-01-02")] }, "traffic"), `14 MB in all, most 9 MB on ${labels["2026-12-31"]} (with days before it)`);
  assert.match(words({ months: [month("2026-12", { highest_disk_bytes: GB }), month("2027-01")] }, "disk", "months"), /^Highest 1 GB in .*2026$/);
  assert.match(words({}, "traffic", "months"), /^2 GB in all, most 1 GB in /);
  const list = lib.slots(answer({ days: [day("2026-12-31", { includes_earlier: true })] }), "days");
  assert.equal(plain(lib.chartSentence(list, "traffic", "days")), "Traffic in the last 30 days: 5 MB in all.");
  assert.match(plain(lib.slotWords(list.at(-3), "traffic")), /: 5 MB, with days before it$/);
  assert.match(plain(lib.slotWords(list.at(-3), "disk")), /: 100 MB$/);
  assert.match(lib.slotWords(list.at(-1), "disk"), /: not recorded$/);
});

test("it says since when it records, while that is within the chart", () => {
  const list = lib.slots(answer(), "days"), months = lib.slots(answer(), "months");
  assert.equal(lib.recordedSince(list, "2026-12-31"), `Recorded since ${list.at(-3).long}.`);
  assert.equal(lib.recordedSince(months, "2026-12-31"), `Recorded since ${months.at(-2).long}.`);
  // Longer than the chart: the days missing at its start are only not recorded.
  for (const since of [undefined, "2026-10-01", "2026-12-04"]) assert.equal(lib.recordedSince(list, since), "", since);
});

test("asking", async () => {
  const original = globalThis.fetch;
  let asked;
  try {
    globalThis.fetch = async (url) => { asked = url; return new Response(JSON.stringify(answer()), { status: 200 }); };
    assert.equal((await lib.getUsageHistory(id)).days.length, 2);
    assert.equal(asked, `/api/v1/websites/sites/${id}/usage-history`);
    globalThis.fetch = async () => new Response(JSON.stringify({ detail: "This panel does not record it." }), { status: 503 });
    await assert.rejects(lib.getUsageHistory(id), (e) => e.why === "This panel does not record it." && e.status === 503 && e.next.length > 0);
    globalThis.fetch = async () => new Response("{}", { status: 401 });
    await assert.rejects(lib.getUsageHistory(id), (e) => e.why === "Your sign-in has ended.");
    globalThis.fetch = async () => new Response("{}", { status: 200 });
    await assert.rejects(lib.getUsageHistory(id), /could not be loaded/);
    globalThis.fetch = async () => { throw new Error("no"); };
    await assert.rejects(lib.getUsageHistory(id), (e) => e.why === "The panel could not reach its server.");
    await assert.rejects(lib.getUsageHistory("../x"), (e) => e.status === 404);
  } finally { globalThis.fetch = original; }
});
