// The services websites run on and their logs: words, checks and requests,
// with synthetic answers; no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./hosting-services.ts", import.meta.url), "utf8");
const api = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const service = (id, change = {}) => ({ id, unit: `${id}.service`, state: "running", since: "2027-01-01T05:12:19Z", restart: true, ...change });
const report = (change = {}) => ({ $schema: "http://127.0.0.1/HostingServicesReport.json", items: [service("web"), service("dns"), service("ssh", { restart: false })], recent: [{ service: "web", result: "restarted", at: "2027-01-01T06:00:00Z" }, { service: "web", result: "failed", at: "2026-12-31T06:00:00Z" }], ...change });
const log = (change = {}) => ({ service: "web", problems: false, more: true, lines: [{ at: "2027-01-01T05:12:19.5Z", level: "error", program: "lshttpd", text: "[config] bad line" }, { text: "  it goes on" }], ...change });
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

async function withFetch(answer, work) {
  const original = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (url, init) => { calls.push({ url, method: init.method, csrf: init.headers["X-CSRF-Token"], body: init.body }); return answer(url, init); };
  try { await work(); } finally { globalThis.fetch = original; }
  return calls;
}

test("the server's answers are read strictly", () => {
  const services = api.parseHostingServices(report());
  assert.equal(services.items.length, 3);
  assert.equal(api.lastRestart(services, "web").result, "restarted", "the newest of two");
  assert.equal(api.lastRestart(services, "dns"), undefined);
  assert.equal(api.parseHostingServices(report({ items: [service("web", { since: undefined, state: "stopped" })] })).items[0].since, undefined);
  for (const wrong of [null, [], {}, report({ items: {} }), report({ items: [service("WEB")] }), report({ items: [service("web", { state: "fine" })] }), report({ items: [service("web", { since: "soon" })] }),
    report({ items: [service("web", { restart: "yes" })] }), report({ recent: [{ service: "web", result: "done", at: "2027-01-01T06:00:00Z" }] }), report({ recent: [{ service: "web", result: "failed" }] })]) assert.equal(api.parseHostingServices(wrong), undefined, JSON.stringify(wrong));
  assert.deepEqual(api.parseServiceLog(log(), "web").lines[1], { text: "  it goes on", level: "" });
  for (const wrong of [log({ service: "dns" }), log({ lines: ["text"] }), log({ lines: [{ text: "x", level: "fatal" }] }), log({ lines: [{ text: "x", at: "soon" }] }), log({ more: 1 }), undefined]) assert.equal(api.parseServiceLog(wrong, "web"), undefined);
});

test("every service of the server's list has words, and a restart says what stops", () => {
  const listed = readFileSync(new URL("../../../internal/api/hosting_services.go", import.meta.url), "utf8").match(/enum:"(web,[a-z,]+)"/)[1].split(",");
  assert.ok(listed.length >= 8);
  for (const id of listed) {
    assert.notEqual(api.serviceTitle(id), id, id);
    if (!["ssh", "panel", "helper"].includes(id)) assert.match(api.serviceStops(id), /\.$/, id);
  }
  assert.equal(api.restartQuestion(service("web")), "Restart the web server?");
  assert.equal(api.restartQuestion(service("web", { state: "failed" })), "Start the web server?");
  assert.equal(api.restartedWords(service("database")), "The database server was restarted and is running.");
  assert.equal(api.restartedWords(service("database", { state: "stopped" })), "The database server is running again.");
  assert.equal(api.restartWords({ service: "web", result: "failed", at: "" }, "Today"), "Today, and it did not start");
});

test("the log that is shown, its lines and its summary", () => {
  const items = api.parseHostingServices(report()).items;
  assert.equal(api.chosenLog("dns", items), "dns");
  assert.equal(api.chosenLog("server", items), "server");
  assert.equal(api.chosenLog("nginx", items), "web", "one this server does not have opens the first");
  assert.equal(api.chosenLog("", []), "server");
  const lines = api.parseServiceLog(log(), "web").lines;
  assert.equal(api.findLines(lines, " BAD lshttpd ").length, 1, "every word, in any case, also the program");
  assert.equal(api.findLines(lines, "").length, 2);
  assert.equal(api.findLines(lines, "nothing").length, 0);
  assert.equal(api.logWords(api.parseServiceLog(log(), "web"), 2, ""), "The last 2 lines, the newest at the end.");
  assert.equal(api.logWords(api.parseServiceLog(log(), "web"), 1, "bad"), "1 line found in the last 2 lines.");
  assert.equal(api.logWords({ service: "web", problems: true, more: false, lines: [] }, 0, ""), "No warnings or errors in this log.");
  assert.equal(api.logWords({ service: "web", problems: false, more: false, lines: [] }, 0, "x"), "This log is empty.");
  assert.equal(api.logText(lines), "2027-01-01T05:12:19.5Z ERROR lshttpd [config] bad line\n  it goes on");
});

test("a restart sends its one choice, and only with a session", async () => {
  let calls = await withFetch(() => json(report()), async () => {
    await api.restartService("web", false, "token");
    await api.restartService("web", true, "token");
    await api.getServiceLog("web", false).catch(() => {});
    await api.getServiceLog("web", true).catch(() => {});
  });
  assert.deepEqual(calls.map((c) => [c.method, c.url, c.csrf, c.body]), [
    ["POST", "/api/v1/hosting-services/web/restart", "token", "{}"],
    ["POST", "/api/v1/hosting-services/web/restart", "token", '{"even_if_busy":true}'],
    ["GET", "/api/v1/hosting-services/web/log", undefined, undefined],
    ["GET", "/api/v1/hosting-services/web/log?problems=true", undefined, undefined],
  ]);
  calls = await withFetch(() => json(report()), async () => {
    await assert.rejects(api.restartService("web", false, ""), { status: 401, next: "Sign in again, then try again." });
  });
  assert.equal(calls.length, 0);
});

test("an error says what happened, why, and what to do next", async () => {
  const answer = (status, body) => () => json(body, status);
  await withFetch(answer(409, { detail: "A backup is running, so nothing was restarted.", error: "service_busy" }), () =>
    assert.rejects(api.restartService("database", false, "t"), { busy: true, message: "The service was not restarted.", why: "A backup is running, so nothing was restarted." }));
  await withFetch(answer(409, { detail: "Sifruno is being updated." }), () => assert.rejects(api.restartService("database", false, "t"), { busy: false }));
  await withFetch(answer(422, { detail: "It did not start.", errors: [{ message: "Job for\npdns.service failed" }] }), () =>
    assert.rejects(api.restartService("dns", false, "t"), { why: "It did not start.", next: "", technical: "POST /api/v1/hosting-services/dns/restart returned HTTP 422; Job for pdns.service failed" }));
  await withFetch(answer(500, {}), () => assert.rejects(api.getServiceLog("dns", false), { message: "The log could not be loaded.", why: "The server answered with an error (HTTP 500)." }));
  await withFetch(answer(200, { items: [] }), () => assert.rejects(api.restartService("dns", false, "t"), { message: "The panel could not confirm the restart." }));
  await withFetch(() => { throw new TypeError("network"); }, () => assert.rejects(api.getHostingServices(), { why: "The panel could not reach its server." }));
});
