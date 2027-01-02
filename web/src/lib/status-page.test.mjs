// The status page's words, rules and requests, without a browser. What the
// server answers is the real handler's own (internal/api/testdata, written by
// TestStatusPageAnswersFile), not one made up here. Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sp = await import(moduleURL(read("./status-page.ts").replace('"./website-note"', JSON.stringify(moduleURL(read("./website-note.ts"))))));
const answers = JSON.parse(read("../../../internal/api/testdata/status-page-answers.json"));

// The next answer of the server, and the request it was given for.
function serve(t, answer) {
  const asked = [];
  t.mock.method(globalThis, "fetch", async (url, init) => {
    asked.push({ url, ...init });
    if (answer instanceof Error) throw answer;
    return new Response(JSON.stringify(answer.body), { status: answer.status, headers: { "Content-Type": "application/json" } });
  });
  return asked;
}

test("a visitor's page: the real answer, read whole, without the session's cookie", async (t) => {
  const asked = serve(t, answers["public, a problem"]);
  const { view } = await sp.readStatus();
  assert.equal(asked[0].url, "/api/v1/status-page");
  assert.equal(asked[0].credentials, "omit");
  assert.deepEqual(view.groups.map((g) => [g.id, g.state]), [["websites", "works"], ["email", "problem"], ["databases", "works"], ["dns", "works"], ["panel", "works"]]);
  assert.equal(view.groups[1].since, "2027-01-01T11:00:00Z");
  assert.deepEqual(view.messages.map((m) => [sp.messageTitle(m), m.state, sp.isFinished(m)]), [["Problem", "open", false], ["Planned maintenance", "planned", false], ["Problem", "closed", true]]);
  assert.equal(view.messages[0].texts[0].text, "Email is slow.\n<b>We are on it.</b>");
  assert.deepEqual(sp.newestFirst(view.messages[2]).map((e) => e.text), ["Fixed.", "Old."]);
  assert.deepEqual(sp.summaryOf(view.groups), { state: "problem", words: "Some services have a problem" });
});

test("off, too many, no answer, a broken answer", async (t) => {
  for (const [answer, want] of [
    [answers["public, off"], { off: true }], [{ status: 404, body: {} }, { off: true }], [answers["public, too many"], { failed: "busy" }],
    [new TypeError("network"), { failed: "unreachable" }], [{ status: 200, body: { groups: 1 } }, { failed: "broken" }], [{ status: 502, body: {} }, { failed: "broken" }],
  ]) {
    serve(t, answer);
    assert.deepEqual(await sp.readStatus(), want);
    t.mock.restoreAll();
  }
});

test("the page never says more than is known", () => {
  const before = sp.parseStatus(answers["public, before the first look"].body);
  assert.equal(before.checked_at, undefined);
  assert.equal(sp.summaryOf(before.groups).state, "unknown");
  const works = sp.parseStatus(answers["public, all works"].body);
  assert.deepEqual(sp.summaryOf(works.groups), { state: "works", words: "All services work" });
  assert.equal(sp.summaryOf([...works.groups.slice(1), { id: "websites", state: "unknown" }]).state, "unknown");
  assert.equal(sp.summaryOf([]).state, "unknown");
  // What was known, when the next request fails.
  assert.ok(sp.noneKnown(works.groups).every((g) => g.state === "unknown" && g.since === undefined));
  // A state this panel does not know is not "Works"; a group without a name is left out.
  const odd = sp.parseStatus({ groups: [{ id: "email", state: "fine" }, { id: "constructor", state: "works" }, { id: "fax", state: "works" }], messages: [] });
  assert.deepEqual(odd.groups, [{ id: "email", state: "unknown" }]);
});

test("an answer in another form is refused", () => {
  const good = answers["public, a problem"].body;
  for (const change of [{ groups: [{ id: 1 }] }, { groups: [{ id: "email", state: "works", since: "soon" }] }, { checked_at: "now" }, { messages: [{}] },
    { messages: [{ ...good.messages[1], ends: undefined }] }, { messages: [{ ...good.messages[0], state: "gone" }] }, { messages: [{ ...good.messages[0], texts: [] }] }, { messages: [{ ...good.messages[0], texts: [{ at: "2027-01-01T10:00:00Z", text: 1 }] }] }]) {
    assert.equal(sp.parseStatus({ ...good, ...change }), undefined, JSON.stringify(change));
  }
  const settings = answers["settings, a problem"].body;
  for (const change of [{ enabled: "yes" }, { revision: -1 }, { revision: undefined }, { messages: good.messages }]) assert.equal(sp.parseStatusSettings({ ...settings, ...change }), undefined, JSON.stringify(change));
});

test("Settings reads the real answer, saved and never saved", async (t) => {
  const asked = serve(t, answers["settings, a problem"]);
  const settings = await sp.getStatusSettings();
  assert.equal(`${asked[0].method} ${asked[0].url}`, sp.readRoute);
  assert.deepEqual([settings.enabled, settings.revision, settings.messages.map((m) => m.id)], [true, 5, ["message-1", "message-2", "message-3"]]);
  const never = sp.parseStatusSettings(answers["settings, never saved"].body);
  assert.deepEqual(never, { enabled: false, revision: 0, groups: [], messages: [] });
});

test("the changes send what the server takes", async (t) => {
  const asked = serve(t, answers["settings, a problem"]);
  const starts = "2027-03-01T22:00", ends = "2027-03-01T23:30";
  await sp.switchStatusPage(true, 1, "csrf");
  await sp.writeMessage({ kind: "problem", text: " Email is slow.\r\n", starts, ends }, 2, "csrf");
  await sp.writeMessage({ kind: "maintenance", text: "New disks.", starts, ends }, 3, "csrf");
  await sp.updateMessage("m", "Longer.", "", 4, "csrf");
  await sp.updateMessage("m", "Longer.", "2027-03-02T01:00:00Z", 4, "csrf");
  await sp.closeMessage("m", " ", 5, "csrf");
  await sp.closeMessage("m", "Done.", 5, "csrf");
  await sp.removeMessage("m", 6, "csrf");
  assert.deepEqual(asked.map((a) => [a.url.replace("/api/v1/status-page", ""), JSON.parse(a.body)]), [
    ["/settings", { enabled: true, expected_revision: 1 }],
    ["/messages", { kind: "problem", text: "Email is slow.", expected_revision: 2 }],
    ["/messages", { kind: "maintenance", text: "New disks.", starts: sp.fieldTime(starts), ends: sp.fieldTime(ends), expected_revision: 3 }],
    ["/messages/update", { id: "m", text: "Longer.", expected_revision: 4 }],
    ["/messages/update", { id: "m", text: "Longer.", ends: "2027-03-02T01:00:00Z", expected_revision: 4 }],
    ["/messages/close", { id: "m", expected_revision: 5 }],
    ["/messages/close", { id: "m", text: "Done.", expected_revision: 5 }],
    ["/messages/remove", { id: "m", expected_revision: 6 }],
  ]);
  assert.ok(asked.every((a) => a.method === "POST" && a.headers["X-CSRF-Token"] === "csrf" && a.credentials === "same-origin"));
});

test("the server's refusals: what happened, why, what to do next", async (t) => {
  const refused = async (answer, run = () => sp.switchStatusPage(false, 1, "csrf")) => {
    serve(t, answer);
    const error = await run().then(() => assert.fail("not refused"), (e) => e);
    t.mock.restoreAll();
    return error;
  };
  const field = await refused(answers["refused, a field"]);
  assert.deepEqual([field.field, field.stale, field.why], ["ends", false, "The maintenance would end before it starts. Choose a later end. Nothing changed."]);
  const stale = await refused(answers["refused, stale"]);
  assert.ok(stale.stale && stale.why.startsWith("Another admin changed the status page"));
  assert.ok((await refused(answers["refused, gone"])).stale);
  assert.equal((await refused({ status: 503, body: { detail: "The file is damaged. Move it out of the way." } })).next, "");
  const lost = await refused(new TypeError("network"));
  assert.deepEqual([lost.message, lost.next], ["The panel could not confirm the change.", "Reload the page to see what is saved."]);
  assert.equal((await refused(answers["settings, a problem"], () => sp.switchStatusPage(true, 1, ""))).status, 401);
});

test("the form: the words and the times", () => {
  const now = Date.parse("2027-01-01T10:20:00Z");
  const first = sp.firstTimes(new Date(now));
  assert.deepEqual([new Date(first.starts).getMinutes(), Date.parse(first.ends) - Date.parse(first.starts)], [0, 3_600_000]);
  assert.ok(Date.parse(first.starts) > now);
  assert.equal(sp.fieldTime(sp.localField(new Date("2027-03-01T22:05:00Z"))), "2027-03-01T22:05:00Z");
  assert.equal(sp.fieldTime(""), "");
  assert.equal(sp.fieldTime("soon"), "");
  const at = (h) => sp.localField(new Date(now + h * 3_600_000));
  const draft = (part) => sp.draftProblems({ kind: "maintenance", text: "a", starts: at(1), ends: at(2), ...part }, now);
  assert.deepEqual(draft({}), {});
  assert.deepEqual(Object.keys(draft({ text: " " })), ["text"]);
  assert.deepEqual(Object.keys(draft({ text: "a".repeat(1001) })), ["text"]);
  assert.deepEqual(Object.keys(draft({ starts: "" })), ["starts"]);
  assert.deepEqual(Object.keys(draft({ ends: "" })), ["ends"]);
  // The same words as the server's, whose answer this is.
  assert.equal(`${draft({ ends: at(0.5) }).ends} Nothing changed.`, answers["refused, a field"].body.detail);
  assert.deepEqual(Object.keys(draft({ starts: at(-3), ends: at(-1) })), ["ends"]);
  assert.deepEqual(sp.draftProblems({ kind: "problem", text: "a", starts: "", ends: "" }, now), {});
  assert.equal(sp.textProblem("", false), "");
  // The store's own sentences (internal/statuspage/record.go).
  const store = read("../../../internal/statuspage/record.go");
  for (const words of [draft({ starts: "" }).starts, draft({ ends: "" }).ends, draft({ starts: at(-3), ends: at(-1) }).ends]) assert.ok(store.includes(words), words);
});

test("the address customers get: none when the panel was opened on the server itself", () => {
  assert.equal(sp.pageAddress("https://panel.example.com:8443"), "https://panel.example.com:8443/status");
  for (const origin of ["http://127.0.0.1:8080", "http://localhost:8080", "http://[::1]:8080", "null"]) assert.equal(sp.pageAddress(origin), "");
});

test("a visitor's language: the one chosen here, else the browser's, else English", async () => {
  const source = read("./languages.ts").replace(/^import .* from "@\/lib\/i18n";$/gm, "");
  const { visitorLanguage } = await import(moduleURL(source));
  assert.equal(visitorLanguage(["hi-IN", "en"]), "hi");
  assert.equal(visitorLanguage(["fr", "ur-PK", "hi"]), "ur-Latn");
  assert.equal(visitorLanguage(["en-GB", "hi"]), "en");
  assert.equal(visitorLanguage(["fr"]), "en");
  assert.equal(visitorLanguage([]), "en");
  globalThis.localStorage = { getItem: () => "hi" };
  try { assert.equal(visitorLanguage(["ur"]), "hi"); } finally { delete globalThis.localStorage; }
});

test("maintenance closed before it began was called off, not done", () => {
  const m = { kind: "maintenance", state: "closed", starts: "2027-01-03T08:00:00Z", ends: "2027-01-03T10:00:00Z", texts: [] };
  const early = { ...m, closed_at: "2027-01-02T08:00:00Z" }, late = { ...m, closed_at: "2027-01-03T08:30:00Z" };
  assert.deepEqual([early, late].map((v) => [sp.calledOff(v), sp.messageTitle(v)]), [[true, "Planned maintenance"], [false, "Maintenance"]]);
  assert.equal(sp.calledOff({ kind: "problem", state: "closed", closed_at: "2027-01-02T08:00:00Z", texts: [] }), false);
});
