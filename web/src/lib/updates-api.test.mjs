// Updates page client checks with synthetic answers and fetch responses; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const sitesURL = moduleURL(readFileSync(new URL("./sites-api.ts", import.meta.url), "utf8"));
const api = await import(moduleURL(readFileSync(new URL("./updates-api.ts", import.meta.url), "utf8").replace('"./sites-api"', JSON.stringify(sitesURL))));

const notes = "https://github.com/CodeWithJuber/sifruno/releases/tag/v1.3.0";
const latest = (change = {}) => ({ state: "found", tag: "v1.3.0", published_at: "2026-12-08T10:00:00Z", notes_url: notes, installable: true, checked_at: "2026-12-09T09:00:00Z", ...change });
const report = (change = {}) => ({ $schema: "http://127.0.0.1:8080/UpdatesReport.json", installed: { version: "v1.2.3", release: true }, latest: latest(), update_available: true, release_installable: false, can_update: true, run: null, ...change });
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-09T10:15:00Z" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

// Answers the session read, then hands every other request to answer.
function server(answer) {
  const calls = [];
  const mock = async (url, init) => {
    if (url === "/api/v1/session") return json(session);
    calls.push({ url, method: init.method, headers: init.headers, credentials: init.credentials, body: init.body === undefined ? undefined : JSON.parse(init.body) });
    return answer(url, init);
  };
  return { calls, mock };
}

test("the server's answer is read strictly", () => {
  const parsed = api.parseUpdatesReport(report());
  assert.deepEqual(parsed, { installed: { version: "v1.2.3", release: true }, latest: latest(), update_available: true, release_installable: false, can_update: true, run: null });
  // Each state GitHub's answer can have.
  for (const state of ["none", "unreachable", "limited", "unreadable"]) {
    const value = report({ latest: { state, installable: false, checked_at: "2026-12-09T09:00:00Z", detail: "HTTP 404" }, update_available: false });
    assert.equal(api.parseUpdatesReport(value).latest.state, state);
  }
  assert.equal(api.parseUpdatesReport(report({ latest: null, update_available: false })).latest, null);
  assert.deepEqual(api.parseUpdatesReport(report({ installed: { version: "dev (abc1234-dirty)", release: false, commit: "abc1234-dirty" }, update_available: false, release_installable: true })).installed, { version: "dev (abc1234-dirty)", release: false, commit: "abc1234-dirty" });
  const run = { state: "failed", tag: "v1.3.0", started_at: "2026-12-09T09:01:00Z", finished_at: "2026-12-09T09:02:00Z", exit_status: 1, log: "get.sh: no release tarball\n" };
  assert.deepEqual(api.parseUpdatesReport(report({ run })).run, run);
  assert.equal(api.parseUpdatesReport(report({ run: { state: "running", tag: "" } })).run.tag, "", "a unit started outside the journal has no tag");

  for (const change of [
    (v) => { v.extra = 1; }, (v) => { delete v.run; }, (v) => { delete v.latest; }, (v) => { v.can_update = "yes"; },
    (v) => { v.installed = { version: "1.2.3", release: true }; }, (v) => { v.installed.version = ""; }, (v) => { v.installed.token = "x"; },
    (v) => { v.latest.state = "maybe"; }, (v) => { v.latest.tag = "v1.3.0<script>"; }, (v) => { v.latest.published_at = "yesterday"; },
    (v) => { v.latest.notes_url = "https://example.com/v1.3.0"; }, (v) => { v.latest.notes_url = "javascript:alert(1)"; },
    (v) => { v.latest.installable = false; }, (v) => { v.latest = { state: "none", tag: "v1.3.0", installable: false, checked_at: "2026-12-09T09:00:00Z" }; },
    (v) => { v.latest = { state: "none", installable: false, checked_at: "2026-12-09T09:00:00Z" }; },
    (v) => { v.run = { state: "done", tag: "v1.3.0" }; }, (v) => { v.run = { state: "failed", tag: "latest" }; },
    (v) => { v.run = { state: "failed", tag: "v1.3.0", exit_status: 0 }; }, (v) => { v.run = { state: "failed", tag: "v1.3.0", log: "x".repeat(16385) }; },
    (v) => { v.run_problem = "line\nbreak"; }, (v) => { delete v.release_installable; }, (v) => { v.release_installable = "yes"; },
    // A development build is never told a release is an update; a release install has no replace action.
    (v) => { v.installed = { version: "dev (abc1234)", release: false, commit: "abc1234" }; },
    (v) => { v.update_available = false; v.release_installable = true; },
    (v) => { v.installed = { version: "dev (abc1234)", release: false, commit: "abc1234" }; v.latest = { state: "none", installable: false, checked_at: "2026-12-09T09:00:00Z" }; v.update_available = false; v.release_installable = true; },
  ]) { const value = report(); change(value); assert.equal(api.parseUpdatesReport(value), undefined, change.toString()); }
  assert.equal(api.parseUpdatesReport(report({ latest: latest({ tag: "nightly", installable: false }), update_available: false })).latest.tag, "nightly");
  assert.equal(api.parseUpdatesReport(report({ latest: latest({ notes_url: "https://github.com/CodeWithJuber/sifruno/releases" }) })).latest.notes_url, "https://github.com/CodeWithJuber/sifruno/releases");
});

test("the page names the installed Sifruno and the latest release", () => {
  assert.equal(api.installedSentence({ version: "v1.2.3", release: true }), "Sifruno v1.2.3 is installed");
  assert.equal(api.installedSentence({ version: "dev (abc1234)", release: false, commit: "abc1234" }), "A development build of Sifruno is installed");
  assert.equal(api.installedSentence({ version: "unknown", release: false }), "This Sifruno build does not say which version it is");

  const parse = (change) => api.parseUpdatesReport(report(change));
  assert.deepEqual(api.releaseView(parse()), { kind: "available", tag: "v1.3.0" });
  assert.deepEqual(api.releaseView(parse({ installed: { version: "v1.3.0", release: true }, update_available: false })), { kind: "current", tag: "v1.3.0" });
  // A development build is not offered an update, but can install the release as its own choice.
  const dev = { installed: { version: "dev (abc1234)", release: false, commit: "abc1234" }, update_available: false, release_installable: true };
  assert.deepEqual(api.releaseView(parse(dev)), { kind: "replaceable", tag: "v1.3.0" });
  assert.deepEqual(api.releaseView(parse({ ...dev, installed: { version: "unknown", release: false } })), { kind: "replaceable", tag: "v1.3.0" });
  assert.deepEqual(api.releaseView(parse({ ...dev, release_installable: false })), { kind: "current", tag: "v1.3.0" }, "never an update");
  assert.deepEqual(api.releaseView(parse({ latest: { state: "none", installable: false, checked_at: "2026-12-09T09:00:00Z", detail: "HTTP 404" }, update_available: false })), { kind: "none" });
  assert.deepEqual(api.releaseView(parse({ latest: null, update_available: false })), { kind: "not-checked" });
  assert.deepEqual(api.releaseView(parse({ latest: latest({ tag: "nightly", installable: false }), update_available: false })), { kind: "not-installable", tag: "nightly" });

  const unreachable = api.releaseView(parse({ latest: { state: "unreachable", installable: false, checked_at: "2026-12-09T09:00:00Z", detail: "dial tcp: lookup api.github.com: no such host" }, update_available: false }));
  assert.equal(unreachable.kind, "problem");
  assert.match(unreachable.problem.what, /could not ask GitHub/);
  assert.match(unreachable.problem.next, /api\.github\.com over HTTPS \(port 443\).*Check again/);
  assert.match(unreachable.problem.technical, /no such host/);
  const limited = api.releaseView(parse({ latest: { state: "limited", installable: false, checked_at: "2026-12-09T09:00:00Z", detail: "HTTP 403, the limit resets at 2026-12-09T10:00:00Z" }, update_available: false }));
  assert.match(limited.problem.why, /too often/);
  assert.match(limited.problem.technical, /resets at 2026-12-09T10:00:00Z/);
  assert.match(api.releaseView(parse({ latest: { state: "unreadable", installable: false, checked_at: "2026-12-09T09:00:00Z" }, update_available: false })).problem.what, /could not be read/);
});

test("the running or last update: progress, success, failure in the panel's error style", () => {
  const now = new Date("2026-12-09T09:10:00Z");
  const parse = (change) => api.parseUpdatesReport(report(change));
  assert.deepEqual(api.runView(parse(), now), { kind: "quiet" });
  assert.deepEqual(api.runView(parse({ run: { state: "running", tag: "v1.3.0", started_at: "2026-12-09T09:01:00Z" } }), now), { kind: "running", tag: "v1.3.0", startedAt: "2026-12-09T09:01:00Z" });
  assert.equal(api.watching(parse({ run: { state: "running", tag: "v1.3.0" } })), true);
  assert.equal(api.watching(parse({ run: { state: "succeeded", tag: "v1.3.0" } })), false);
  assert.equal(api.watching(undefined), false);

  // Back on the new release: announced while recent or watched, then quiet.
  const done = { installed: { version: "v1.3.0", release: true }, update_available: false, run: { state: "succeeded", tag: "v1.3.0", started_at: "2026-12-09T09:01:00Z", finished_at: "2026-12-09T09:03:00Z" } };
  assert.deepEqual(api.runView(parse(done), now), { kind: "succeeded", tag: "v1.3.0", finishedAt: "2026-12-09T09:03:00Z", panelBehind: false });
  assert.deepEqual(api.runView(parse(done), new Date("2026-12-10T09:10:00Z")), { kind: "quiet" });
  assert.equal(api.runView(parse(done), new Date("2026-12-10T09:10:00Z"), true).kind, "succeeded");
  // Finished, but this panel still answers with the old release.
  assert.equal(api.runView(parse({ run: done.run }), new Date("2026-12-10T09:10:00Z")).panelBehind, true);

  const failed = api.runView(parse({ run: { state: "failed", tag: "v1.3.0", exit_status: 1, log: "get.sh: SHA256SUMS does not match\n" } }), now);
  assert.equal(failed.kind, "problem");
  assert.equal(failed.problem.what, "The update to Sifruno v1.3.0 failed");
  assert.match(failed.problem.why, /exit status 1 .*still runs Sifruno v1\.2\.3/);
  assert.match(failed.problem.next, /Technical details.*Update now.*docs\/installation\.md, Update Sifruno/);
  assert.match(failed.problem.technical, /exit status 1\nLast lines of \/var\/lib\/sifruno-update\/update\.log:\nget\.sh: SHA256SUMS does not match/);
  const interrupted = api.runView(parse({ run: { state: "interrupted", tag: "v1.3.0" } }), now);
  assert.equal(interrupted.problem.what, "The update to Sifruno v1.3.0 did not finish");
  assert.match(interrupted.problem.technical, /has no output yet/);
  // The new release did not start and the server put the old one back.
  const back = api.runView(parse({ run: { state: "failed", tag: "v1.3.0", exit_status: 20, log: "the helper did not start\n" } }), now).problem;
  assert.equal(api.runView(parse({ run: { state: "failed", tag: "v1.3.0", exit_status: 20 } }), now).wentBack, "v1.3.0");
  assert.equal(api.runView(parse({ run: { state: "failed", tag: "v1.3.0", exit_status: 1 } }), now).wentBack, undefined);
  assert.equal(back.what, "The update to Sifruno v1.3.0 did not work, so this server went back to v1.2.3");
  assert.match(back.next, /nothing you need to do now/);
  assert.match(back.technical, /the helper did not start/);
  // A later release was installed on the server since.
  for (const state of ["failed", "interrupted"]) assert.deepEqual(api.runView(parse({ installed: { version: "v1.10.0", release: true }, update_available: false, run: { state, tag: "v1.9.0", ...(state === "failed" ? { exit_status: 20 } : {}) } }), now), { kind: "quiet" });
  // The panel is the new release, but the update ended with an error: the page
  // says so, and no longer once it is old, or has no time.
  const half = { installed: { version: "v1.3.0", release: true }, update_available: false, run: { state: "failed", tag: "v1.3.0", exit_status: 1, finished_at: "2026-12-09T09:03:00Z" } };
  assert.match(api.runView(parse(half), now).problem.what, /v1\.3\.0 stopped before it finished/);
  assert.deepEqual(api.runView(parse(half), new Date("2026-12-10T09:10:00Z")), { kind: "quiet" });
  // What failed was installed later another way: nothing to announce.
  assert.deepEqual(api.runView(parse({ installed: { version: "v1.3.0", release: true }, update_available: false, run: { state: "failed", tag: "v1.3.0", exit_status: 1 } }), now), { kind: "quiet" });
});

test("a Panel helper that does not answer does not end an update the page watches", () => {
  const parse = (change) => api.parseUpdatesReport(report(change));
  const silent = parse({ run_problem: "The Panel helper did not answer." });
  const running = parse({ run: { state: "running", tag: "v1.3.0", started_at: "2026-12-09T09:01:00Z" } });
  const done = parse({ installed: { version: "v1.3.0", release: true }, update_available: false, run: { state: "succeeded", tag: "v1.3.0", finished_at: "2026-12-09T09:03:00Z" } });
  assert.equal(api.helperSilent(silent), true);
  assert.equal(api.helperSilent(running), false);
  assert.equal(api.helperSilent(undefined), false);
  assert.equal(api.watching(silent), true, "the page asks again by itself");
  const kept = api.keepRun(running, silent);
  assert.deepEqual(kept.run, running.run);
  assert.equal(api.runView(kept).kind, "running");
  assert.deepEqual(api.keepRun(kept, silent).run, running.run, "for as long as the helper does not answer");
  assert.equal(api.keepRun(kept, done), done, "the helper's own answer counts");
  assert.equal(api.keepRun(undefined, silent), silent);
  assert.equal(api.keepRun(done, silent), silent, "an update that is over is not brought back");
  // A panel that never has a helper: nothing to wait for.
  const without = parse({ can_update: false, run_problem: "The panel does not run with the Panel helper here." });
  assert.equal(api.helperSilent(without), false);
  assert.equal(api.watching(without), false);
});

test("Update now refused because an update already runs: the page follows that one until it shows", async () => {
  const busy = { status: 409, title: "Conflict", detail: "An update is already running on this server, and one runs at a time, so nothing else was started.", error: "update_running", errors: [{ message: "account service: hostaccounts: conflict" }] };
  const notLatest = { status: 409, title: "Conflict", detail: "Sifruno v1.3.0 is not the latest release the panel knows of, so nothing was started." };
  for (const [answer, follows] of [[busy, true], [notLatest, false]]) {
    const mock = async (url) => String(url).endsWith("/session") ? json(session) : json(answer, 409);
    await withFetch(mock, async () => {
      await assert.rejects(api.startUpdate("v1.3.0"), (e) => api.alreadyRunning(e) === follows);
    });
  }
  assert.equal(api.alreadyRunning(new Error("x")), false);
  const since = new Date("2026-12-09T09:05:00Z");
  const parse = (change) => api.parseUpdatesReport(report(change));
  assert.equal(api.followed(parse({}), since), false, "no update on the page yet");
  assert.equal(api.followed(parse({ run_problem: "The Panel helper did not answer." }), since), false, "the helper does not say yet");
  assert.equal(api.followed(parse({ run: { state: "running", tag: "v1.3.0" } }), since), true);
  const ended = (at) => parse({ installed: { version: "v1.3.0", release: true }, update_available: false, run: { state: "succeeded", tag: "v1.3.0", finished_at: at } });
  assert.equal(api.followed(ended("2026-12-09T09:06:00Z"), since), true, "it ended after the refusal");
  assert.equal(api.followed(ended("2026-12-09T09:04:00Z"), since), true, "a clock a minute off still counts");
  assert.equal(api.followed(ended("2026-12-08T09:00:00Z"), since), false, "yesterday's update is not the one that runs");
  const problem = api.followProblem(since);
  assert.match(problem.next, /systemctl status sifruno-update/);
  assert.match(problem.technical, /HTTP 409 at 2026-12-09T09:05:00.000Z/);
});

test("a page that waited long enough for the Panel helper says what to do", () => {
  const since = new Date("2026-12-09T09:00:00Z");
  const silent = api.parseUpdatesReport(report({ run_problem: "The Panel helper did not answer." }));
  const problem = api.helperProblem(silent, since);
  assert.equal(problem.what, "The Panel helper does not answer");
  assert.equal(problem.next, "Start it again as said below.");
  assert.match(api.helperCommands.restart, /^systemctl reset-failed sifruno-broker; systemctl restart sifruno-broker$/, "a unit that failed too often starts only after reset-failed");
  assert.match(problem.technical, /^systemctl status sifruno-broker\nGET \/api\/v1\/updates: .*2026-12-09T09:00:00/);
  const updating = api.helperProblem({ ...silent, run: { state: "running", tag: "v1.3.0" } }, since);
  assert.equal(updating.what, "The Panel helper has not answered for 10 minutes");
  assert.match(updating.next, /update\.log, then press Ask again/);
});

test("Start the Panel helper sends an empty object with the session's CSRF token", async () => {
  const { calls, mock } = server(() => json({ restarting: true }, 202));
  await withFetch(mock, async () => { await api.startHelper(); });
  assert.deepEqual(calls.map((c) => [c.method, c.url, c.body, c.headers["X-CSRF-Token"]]), [["POST", "/api/v1/updates/helper", {}, session.csrf_token]]);
  await withFetch(server(() => json({ status: 409, detail: "The Panel helper answers again, so nothing was restarted. Reload the page." }, 409)).mock, async () => {
    await assert.rejects(api.startHelper(), (e) => e.status === 409 && e.message === "The Panel helper was not started" && /answers again/.test(e.why));
  });
  await withFetch(server(() => json({})).mock, async () => {
    await assert.rejects(api.startHelper(), (e) => e instanceof api.UpdatesApiError);
  });
  // The report says whether the button can be there.
  const silent = (change) => api.parseUpdatesReport(report({ run_problem: "The Panel helper did not answer.", ...change }));
  assert.equal(silent({ can_start_helper: true }).can_start_helper, true);
  assert.equal(silent({}).can_start_helper, undefined);
  assert.equal(silent({ can_start_helper: "yes" }), undefined);
});

test("reading asks the updates route, again on Check again", async () => {
  const { calls, mock } = server(() => json(report()));
  await withFetch(mock, async () => {
    assert.equal((await api.getUpdates()).latest.tag, "v1.3.0");
    await api.getUpdates({ refresh: true });
  });
  assert.deepEqual(calls.map((c) => [c.method, c.url, c.credentials]), [["GET", "/api/v1/updates", "same-origin"], ["GET", "/api/v1/updates?refresh=true", "same-origin"]]);
  assert.equal(calls[0].headers["X-CSRF-Token"], undefined);

  await withFetch(server(() => json({ ...report(), surprise: true })).mock, async () => {
    await assert.rejects(api.getUpdates(), (e) => e instanceof api.UpdatesApiError && /not in the form/.test(e.why) && /did not match/.test(e.technical));
  });
  // A customer, or a token: said plainly, with the server's code under Technical details.
  await withFetch(server(() => json({ status: 403, detail: "Customers cannot use this.", error: "customer_not_allowed" }, 403)).mock, async () => {
    await assert.rejects(api.getUpdates(), (e) => e.status === 403 && /Only the server's admins/.test(e.why) && /HTTP 403 \(customer_not_allowed\)/.test(e.technical));
  });
  // The panel restarting: no answer at all.
  await withFetch(async () => { throw new TypeError("Failed to fetch"); }, async () => {
    await assert.rejects(api.getUpdates(), (e) => e.status === 0 && /could not reach its server/.test(e.why) && /network error/.test(e.technical));
  });
});

test("Update now sends exactly the tag with the session's CSRF token", async () => {
  const running = report({ run: { state: "running", tag: "v1.3.0", started_at: "2026-12-09T09:01:00Z" } });
  const { calls, mock } = server(() => json(running));
  await withFetch(mock, async () => {
    assert.equal((await api.startUpdate("v1.3.0")).run.state, "running");
  });
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, "/api/v1/updates");
  assert.equal(calls[0].method, "POST");
  assert.deepEqual(calls[0].body, { tag: "v1.3.0" });
  assert.equal(calls[0].headers["X-CSRF-Token"], session.csrf_token);
  assert.equal(calls[0].headers["Content-Type"], "application/json");

  // A tag that is not a release is never sent.
  const nothing = server(() => json(running));
  await withFetch(nothing.mock, async () => {
    for (const tag of ["latest", "1.3.0", "v1.3", "v1.3.0-rc1", "v1.3.0;reboot", ""]) await assert.rejects(api.startUpdate(tag), (e) => e.status === 422 && /not sent/.test(e.technical));
  });
  assert.equal(nothing.calls.length, 0);

  // The server's own words for a refusal, and its wrapped error under Technical details.
  const busy = { status: 409, title: "Conflict", detail: "An update is already running on this server, and one runs at a time, so nothing else was started.", errors: [{ message: "account service: hostaccounts: conflict" }] };
  await withFetch(server(() => json(busy, 409)).mock, async () => {
    await assert.rejects(api.startUpdate("v1.3.0"), (e) => e.message === "The update did not start" && e.why === busy.detail && /Reload the page/.test(e.next) && /HTTP 409; account service: hostaccounts: conflict/.test(e.technical));
  });
  const notStarted = { status: 422, detail: "The update to Sifruno v1.3.0 did not start: systemd did not start the updater.", errors: [{ message: "account service: Failed to start transient service unit" }] };
  await withFetch(server(() => json(notStarted, 422)).mock, async () => {
    await assert.rejects(api.startUpdate("v1.3.0"), (e) => e.why === notStarted.detail && /command line \(docs\/installation\.md, Update Sifruno\)/.test(e.next) && /Failed to start transient/.test(e.technical));
  });
  // A signed-out session: nothing is sent.
  const signedOut = { calls: [] };
  await withFetch(async (url) => { if (url === "/api/v1/session") return json({ authenticated: false }, 401); signedOut.calls.push(url); return json(running); }, async () => {
    await assert.rejects(api.startUpdate("v1.3.0"), (e) => e.status === 401 && /nothing was sent/.test(e.technical));
  });
  assert.equal(signedOut.calls.length, 0);
});

test("installing a release over a development build is its own explicit request", async () => {
  const running = report({ installed: { version: "dev (abc1234)", release: false, commit: "abc1234" }, update_available: false, release_installable: true, run: { state: "running", tag: "v1.3.0" } });
  const { calls, mock } = server(() => json(running));
  await withFetch(mock, async () => {
    await api.startUpdate("v1.3.0", { replaceDevelopmentBuild: true });
    await api.startUpdate("v1.3.0", { replaceDevelopmentBuild: false });
    await api.startUpdate("v1.3.0");
  });
  assert.deepEqual(calls.map((c) => c.body), [{ tag: "v1.3.0", replace_development_build: true }, { tag: "v1.3.0" }, { tag: "v1.3.0" }]);
  // The server's 409 for a development build without the field, in its own words.
  const refused = { status: 409, detail: "This server runs a development build of Sifruno (dev (abc1234)), so Sifruno cannot tell whether v1.3.0 is newer or older than it, and nothing was started.", errors: [{ message: "POST /api/v1/updates: replace_development_build is not true" }] };
  await withFetch(server(() => json(refused, 409)).mock, async () => {
    await assert.rejects(api.startUpdate("v1.3.0"), (e) => e.status === 409 && e.why === refused.detail && /replace_development_build is not true/.test(e.technical));
  });
});
