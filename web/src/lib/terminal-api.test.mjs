// Terminals on websites, the requests and the words (terminal-api.ts):
// synthetic answers and fetch, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const api = await import(moduleURL(read("./terminal-api.ts")));

const site = "a".repeat(32), id = "0123456789abcdef".repeat(2), csrf = "c".repeat(43);
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": status === 200 ? "application/json" : "application/problem+json" } });
async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { return await operation(); } finally { globalThis.fetch = original; }
}

test("each route is an admin's own in the server's table", () => {
  const table = JSON.parse(read("./customer-routes.json"));
  for (const route of [api.readRoute, api.saveRoute, api.openRoute, `${api.openRoute}/{terminal_id}/input`, `${api.openRoute}/{terminal_id}/close`, `${api.openRoute.replace("POST", "GET")}/{terminal_id}/output`]) assert.equal(table[route], "adminOnly", route);
});

test("each request goes to its route, with the CSRF value where it changes something", async () => {
  const sent = [];
  const answers = [json({ on: false, open: 0, revision: 0, $schema: "x" }), json({ on: true, open: 0, revision: 1 }), json({ id }), new Response(new Uint8Array([0, 0, 0])), new Response(null, { status: 204 }), new Response(null, { status: 204 })];
  await withFetch(async (url, init) => { sent.push([init.method, url, init.headers["X-CSRF-Token"], init.body && JSON.parse(init.body), init.credentials, init.cache]); return answers.shift(); }, async () => {
    assert.deepEqual(await api.getSetting(), { on: false, open: 0, revision: 0 });
    assert.deepEqual(await api.saveSetting(true, 0, csrf), { on: true, open: 0, revision: 1 });
    assert.equal(await api.openTerminal(site, { columns: 80, rows: 24 }, csrf), id);
    const reader = await api.showTerminal(site, id, new AbortController().signal);
    assert.deepEqual([...(await reader.read()).value], [0, 0, 0]);
    await api.typeInTerminal(site, id, { sequence: 3, data: Uint8Array.of(0, 255, 10), pressed: true, resume: false, columns: 0, rows: 0 }, csrf);
    await api.closeTerminal(site, id, csrf);
  });
  const base = `/api/v1/websites/sites/${site}/terminals`;
  assert.deepEqual(sent.map((s) => s.slice(0, 4)), [
    ["GET", "/api/v1/websites/terminals", undefined, undefined], ["POST", "/api/v1/websites/terminals", csrf, { on: true, expected_revision: 0 }],
    ["POST", base, csrf, { columns: 80, rows: 24 }], ["GET", `${base}/${id}/output`, undefined, undefined],
    ["POST", `${base}/${id}/input`, csrf, { sequence: 3, data: "AP8K", pressed: true, resume: false, columns: 0, rows: 0 }], ["POST", `${base}/${id}/close`, csrf, {}],
  ]);
  assert.ok(sent.every((s) => s[4] === "same-origin" && s[5] === "no-store"));
});

test("leaving the page cuts the terminal's answer, long after its headers", async () => {
  const page = new AbortController();
  let cut;
  const reader = await withFetch(async (_, init) => { cut = init.signal; return new Response(new ReadableStream({ start(c) { init.signal.addEventListener("abort", () => c.error(new Error("aborted"))); } })); }, () => api.showTerminal(site, id, page.signal));
  assert.equal(cut.aborted, false);
  page.abort();
  assert.equal(cut.aborted, true);
  await assert.rejects(reader.read());
});

test("a refusal is in the server's words, and nothing of what was typed is in any error", async () => {
  const secret = "made-up-secret";
  const input = { sequence: 1, data: new TextEncoder().encode(secret), pressed: true, resume: false, columns: 0, rows: 0 };
  const failed = (answer, run) => withFetch(typeof answer === "function" ? answer : async () => answer, () => run().then(() => assert.fail("no error"), (e) => e));
  const off = await failed(json({ detail: "Terminals are turned off on this server, so none was opened. Turn them on in Settings, then try again." }, 409), () => api.openTerminal(site, { columns: 80, rows: 24 }, csrf));
  assert.deepEqual([off.status, off.message, off.why, off.next, off.stale], [409, "The terminal did not open.", "Terminals are turned off on this server, so none was opened. Turn them on in Settings, then try again.", "", false]);
  const stale = await failed(json({ detail: "Someone changed this setting." }, 409), () => api.saveSetting(true, 0, csrf));
  assert.equal(stale.stale, true);
  for (const answer of [json({ detail: "This terminal is not open any more." }, 404), json({}, 500), new Response("<html>", { status: 502 }), json({}, 401), json({}, 403), json({}, 429), async () => { throw new TypeError(secret); }]) {
    const e = await failed(answer, () => api.typeInTerminal(site, id, input, csrf));
    assert.ok(e instanceof api.TerminalError && e.why && !JSON.stringify([e.message, e.why, e.next, e.technical]).includes(secret), e.technical);
    assert.ok(!e.technical.includes(Buffer.from(secret).toString("base64")) && !e.technical.includes(id));
    assert.equal(api.unanswered(e), e.status === 0);
  }
  for (const wrong of [{}, { id: "x" }, { id: 7 }, null]) assert.match((await failed(json(wrong), () => api.openTerminal(site, { columns: 80, rows: 24 }, csrf))).why, /not in the form/);
  for (const wrong of [{}, { on: 1, open: 0, revision: 0 }, { on: true, open: -1, revision: 0 }, { on: true, open: 0 }]) assert.equal(api.parseSetting(wrong), undefined);
});

test("every reason of the server has its sentence, and an unknown one still says something", () => {
  const go = read("../../../internal/siteterminal/siteterminal.go") + read("../../../internal/hostaccounts/terminal.go");
  const reasons = [...go.matchAll(/^\t(?:Terminal)?[A-Z]\w+\s*= "([a-z_]+)"$/gm)].map((m) => m[1]);
  assert.ok(reasons.length >= 12, reasons.join());
  assert.deepEqual([...api.endReasons].sort(), [...reasons].sort());
  const sentences = api.endReasons.map((reason) => api.endedWords({ reason }));
  assert.equal(new Set(sentences).size, sentences.length);
  for (const words of [...sentences, api.endedWords(undefined), api.endedWords({ reason: "constructor" }), api.endedWords({ reason: "new_one" })]) assert.match(words, /^[A-Z].+\.$/);
  assert.equal(api.endedWords({ reason: "exited", status: 0 }), "The shell ended.");
  assert.equal(api.endedWords({ reason: "exited", status: 130 }), "The shell ended with exit status 130.");
});

test("a paste that was not taken is told with its reason and what to do", () => {
  const seconds = /terminalTyping = (\d+) \* time\.Second/.exec(read("../../../internal/hostaccounts/terminal_linux.go"))[1];
  assert.ok(api.droppedWords.includes(`took nothing for ${seconds} seconds`), "the server's time");
  assert.match(api.droppedWords, /was not typed.+Ctrl\+C.+only the rest\.$/);
});

test("the warning before an idle terminal ends", () => {
  assert.match(api.quietWords(60), /within a minute/);
  assert.match(api.quietWords(20), /within 20 seconds/);
  assert.match(api.quietWords(150), /within 3 minutes/);
});
