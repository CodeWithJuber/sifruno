// The "Check for updates" client (wordpress-updates-api.ts): it reads the
// server's answer strictly and turns every refusal into what happened, why
// and what to do next. The answers below have the Go handler's shape
// (internal/api/website_wordpress_updates.go). No browser, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const i18nURL = moduleURL(read("./i18n.ts"));
const { setCatalog } = await import(i18nURL);
const api = await import(moduleURL(read("./wordpress-updates-api.ts").replace('"@/lib/i18n"', JSON.stringify(i18nURL))));
// What a screen shows is problemFrom's (websites/state.ts), whose hooks are
// stand-ins that are never called.
const hooksURL = moduleURL("export const useCallback = (f) => f, useEffect = () => {}, useMemo = (f) => f(), useRef = (v) => ({ current: v }), useState = (v) => [v, () => {}];");
const state = await import(moduleURL(read("../websites/state.ts").replace('"@/hooks/use-retry"', JSON.stringify(moduleURL(read("../hooks/use-retry.ts").replace('"react"', JSON.stringify(hooksURL))))).replace('"react"', JSON.stringify(hooksURL))
  .replace('"@/lib/your-host"', JSON.stringify(moduleURL(read("./your-host.ts")))).replace('"@/shell/context"', JSON.stringify(moduleURL("export const useShell = () => ({});")))));
const sitesURL = moduleURL(read("./sites-api.ts")), formatURL = moduleURL(read("./format.ts"));
const backups = await import(moduleURL(read("./site-backups-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL))));

const id = "acc00000000000000000000000000001";
const due = {
  $schema: "http://127.0.0.1:8080/WebsiteWordPressUpdates.json",
  account_id: id, version: "6.7.2", checked_at: "2026-12-20T06:10:00Z",
  core: [{ name: "wordpress", version: "6.7.2", update_version: "6.8.1" }, { name: "wordpress", version: "6.7.2", update_version: "6.7.3" }],
  plugins: [{ name: "akismet", version: "5.3", update_version: "5.4" }, { name: "woocommerce", version: "9.1.0", update_version: "9.4.2" }],
  themes: [],
};
const upToDate = { ...due, core: [], plugins: [], themes: [] };

function server(status, body) {
  const calls = [];
  globalThis.fetch = async (url, init) => {
    calls.push({ url, init });
    return new Response(body === undefined ? "" : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  };
  return calls;
}

test("a check asks for the website by its id only, and reads the answer", async () => {
  const calls = server(200, due);
  const got = await api.checkWordPressUpdates(id);
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, `/api/v1/websites/sites/${id}/wordpress-updates`);
  assert.equal(calls[0].init.method, "GET");
  assert.equal(calls[0].init.body, undefined);
  assert.deepEqual(got, { version: "6.7.2", checked_at: due.checked_at, core: due.core, plugins: due.plugins, themes: [] });
  assert.equal(api.updatesSummary(got), "3 updates available");
  assert.equal(api.newestCore(got).update_version, "6.8.1");
  // Whatever order the server lists them in, and with 6.10 after 6.9.
  assert.equal(api.newestCore({ core: [{ name: "wordpress", version: "6.8", update_version: "6.9.1" }, { name: "wordpress", version: "6.8", update_version: "6.10" }] }).update_version, "6.10");
  assert.equal(api.newestCore({ core: [] }), undefined);
  assert.equal(api.updatesSummary(api.parseWordPressUpdates(upToDate)), "Up to date");
  assert.equal(api.updatesSummary({ core: [], plugins: [due.plugins[0]], themes: [] }), "1 update available");
});

test("an answer the panel does not expect is refused whole", () => {
  const bad = {
    "no version": { ...due, version: undefined },
    "a version that is not one": { ...due, version: "6.x" },
    "checked_at not UTC": { ...due, checked_at: "2026-12-20T06:10:00+04:00" },
    "a list missing": { ...due, themes: undefined },
    "a plugin name with a slash": { ...due, plugins: [{ name: "../etc", version: "1", update_version: "2" }] },
    "a plugin name in capitals": { ...due, plugins: [{ name: "Akismet", version: "1", update_version: "2" }] },
    "markup in a version": { ...due, plugins: [{ name: "a", version: "1", update_version: "<b>2</b>" }] },
    "no newer version": { ...due, plugins: [{ name: "a", version: "1.0", update_version: "1.0" }] },
    "core under another name": { ...due, core: [{ name: "akismet", version: "6.7.2", update_version: "6.8" }] },
    "too many entries": { ...due, themes: Array.from({ length: 501 }, (_, i) => ({ name: `t${i}`, version: "1", update_version: "2" })) },
  };
  for (const [why, answer] of Object.entries(bad)) assert.equal(api.parseWordPressUpdates(answer), undefined, why);
});

test("a refusal says what happened, why and what to do, with the server's words", async () => {
  server(409, { title: "Conflict", status: 409, detail: "This website has no WordPress that the panel can read, so there are no WordPress updates to show." });
  await assert.rejects(api.checkWordPressUpdates(id), (e) => e instanceof api.WordPressUpdatesApiError && e.status === 409 && e.message === api.whatFailed && e.why.startsWith("This website has no WordPress") && e.next === "");
  // Without the server's sentence, the panel says what to do itself.
  server(409, {});
  await assert.rejects(api.checkWordPressUpdates(id), (e) => e.why.length > 0 && e.next.startsWith("Reload the page"));
  server(422, { title: "Unprocessable Entity", status: 422, detail: "WordPress could not finish the update check.", errors: [{ message: "WP-CLI: Error: could not reach wordpress.org" }] });
  await assert.rejects(api.checkWordPressUpdates(id), (e) => e.status === 422 && e.technical.includes("WP-CLI: Error: could not reach wordpress.org") && e.technical.includes("HTTP 422"));
  server(503, {});
  await assert.rejects(api.checkWordPressUpdates(id), (e) => e.status === 503 && e.why.length > 0 && e.next.includes("Sifruno services"));
  server(200, { ...due, version: 7 });
  await assert.rejects(api.checkWordPressUpdates(id), (e) => e.status === 0 && e.why.includes("not in the form"));
});

test("nothing is sent for an address that does not name a website", async () => {
  const calls = server(200, due);
  await assert.rejects(api.checkWordPressUpdates("../x"), (e) => e.status === 0 && e.technical.includes("nothing was sent"));
  assert.equal(calls.length, 0);
});

test("a check that takes too long stops and says so", async () => {
  globalThis.fetch = (_url, init) => new Promise((_, reject) => init.signal.addEventListener("abort", () => reject(new Error("aborted"))));
  await assert.rejects(api.checkWordPressUpdates(id, { timeoutMs: 20 }), (e) => e.status === 0 && e.why.includes("did not answer"));
});

test("Update all names every part the check listed, and says them plainly", () => {
  const u = (core, plugins, themes) => ({
    core: core.map((v) => ({ name: "wordpress", version: "6.7.2", update_version: v })),
    plugins: plugins.map((name) => ({ name, version: "1.0", update_version: "1.1" })),
    themes: themes.map((name) => ({ name, version: "1.0", update_version: "1.1" })),
  });
  assert.deepEqual(api.updateParts(u(["6.8.1"], ["akismet", "hello"], [])), { core: true, plugins: ["akismet", "hello"], themes: [] });
  assert.deepEqual(api.updateParts(u([], [], ["twentytwentyfive"])), { core: false, plugins: [], themes: ["twentytwentyfive"] });
  assert.equal(api.updateList(u(["6.7.3", "6.8.1"], ["a", "b"], ["t"])), "WordPress 6.8.1, 2 plugins and 1 theme");
  assert.equal(api.updateList(u([], ["a"], [])), "1 plugin");
  assert.equal(api.updateList(u(["6.8.1"], [], ["t", "u"])), "WordPress 6.8.1 and 2 themes");
});

test("the section is there for who may check, on a WordPress website that runs, as far as the plan has it", () => {
  const table = JSON.parse(read("./customer-routes.json"));
  // The server lets a customer's session check and update its own website.
  assert.deepEqual([table[api.wordPressUpdatesRoute], table[api.wordPressUpdateRoute]], ["ownWebsite", "ownWebsite"]);
  const site = (change) => ({ kind: "wordpress", state: "active", ...change });
  const customer = { can: (route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]) };
  assert.equal(api.canCheckWordPress(site(), customer, []), true);
  assert.equal(api.canCheckWordPress(site(), customer, ["wordpress", "backups"]), true, "the sign-in and Backups are tools of their own");
  assert.equal(api.canCheckWordPress(site(), customer, ["wordpress_updates"]), false, "a plan without it");
  assert.equal(api.canCheckWordPress(site({ kind: "php" }), customer, []), false);
  for (const state of ["suspended", "recovery_required", "moving", "partly_deleted"]) assert.equal(api.canCheckWordPress(site({ state }), customer, []), false, state);
  assert.equal(api.canCheckWordPress(site(), { can: () => false }, []), false, "a login without the route");
});

// Everything the server can refuse with, from the handler's own source, as a
// customer's screen shows it.
const goWords = Object.fromEntries([...read("../../../internal/api/website_wordpress_updates.go").matchAll(/^\t(wordPressUpdates?[A-Za-z]+)\s*= "([^"]+)"$/gm)].map((m) => [m[1], m[2]]));
const adminOnly = /Sifruno is running|Sifruno services|service log|server's load|Update Sifruno|Set it up under|installer/;

test("a customer's errors name a step it can take, and its host where only the host can act", async () => {
  const shown = async (status, body, host) => {
    server(status, body);
    return api.checkWordPressUpdates(id).then(() => assert.fail("answered"), (e) => state.problemFrom(e, "unused", true, host));
  };
  assert.ok(Object.keys(goWords).length >= 14, Object.keys(goWords).join());
  for (const [name, detail] of Object.entries(goWords).filter(([name]) => name !== "wordPressUpdatesRoute")) {
    const status = name.endsWith("NotSetUp") || name.endsWith("NoAnswer") ? 503 : /StillOn|TooSoon|InTurn|Rest|TooOften/.test(name) ? 429 : 409;
    const p = await shown(status, { title: "x", status, detail });
    const all = `${p.why} ${p.next}`;
    assert.doesNotMatch(all, /whoever runs this server/i, name);
    assert.doesNotMatch(all, adminOnly, name);
    // Nothing is said twice: a refusal that says what to do has no second step.
    if (status !== 503 || /your host/i.test(p.why)) assert.equal(p.next, "", name);
  }
  const named = await shown(503, { detail: goWords.wordPressUpdatesNotSetUp }, "Example Hosting");
  assert.match(named.why, /Example Hosting \(your host\) can update Sifruno/);
  const plan = "This website's plan does not include that. Ask your host if you need it.";
  assert.deepEqual([(await shown(403, { detail: plan })).why, (await shown(403, { detail: plan })).next], [plan, ""]);
  // The server sent no sentence, or no answer came at all.
  for (const status of [401, 403, 404, 409, 422, 429, 500, 503]) {
    const p = await shown(status, {});
    assert.ok(p.why && p.next, status);
    assert.doesNotMatch(p.next, adminOnly, status);
  }
  assert.match((await shown(500, {})).next, /^Try again\. If it keeps failing, contact your host\.$/);
  globalThis.fetch = async () => { throw new TypeError("offline"); };
  await assert.rejects(api.checkWordPressUpdates(id), (e) => state.problemFrom(e, "unused", true).next === "Check that this computer is online, then try again. If it keeps failing, contact your host." && e.next.startsWith("Check that Sifruno is running"));
});

test("an update that did not start, or whose backup failed, says what its customer can do", async () => {
  const start = (status, detail) => {
    globalThis.fetch = async (url) => url === "/api/v1/session"
      ? new Response(JSON.stringify({ authenticated: true, username: "alice", role: "customer", csrf_token: "c".repeat(43), expires_at: "2027-01-02T12:00:00Z" }), { status: 200 })
      : new Response(JSON.stringify({ title: "x", status, detail }), { status });
    return backups.startWordPressUpdate(id, 4, { core: true, plugins: [], themes: [] }).then(() => assert.fail("started"), (e) => e);
  };
  for (const [status, name] of [[429, "wordPressUpdateTooOften"], [422, "wordPressUpdateNotListed"], [409, "wordPressUpdateNoBackup"], [409, "wordPressUpdateBusySlot"], [503, "wordPressUpdateNotSetUp"]]) {
    const e = await start(status, goWords[name]);
    assert.equal(e.why, goWords[name], name);
    assert.equal(state.problemFrom(e, "unused", true).next, "", name);
  }
  assert.equal(state.problemFrom(await start(409, goWords.wordPressUpdateNoBackup), "unused", true, "Example Hosting").why,
    "An update makes a backup first, and backups are not set up on this server, so nothing was updated. Example Hosting (your host) can set them up.");
  const failed = { kind: "update", status: "failed", step: "connect", detail: "ssh: connect", message: "Nothing was updated, because the backup before the update failed. The backup storage server could not be reached, so nothing was backed up." };
  assert.equal(backups.jobFailure(failed, "Example Hosting (your host)").customerNext, "Ask Example Hosting (your host) to check the failure, then check for updates again.");
  assert.equal(backups.jobFailure(failed).adminNext, "Open Technical details to see what to check, then check for updates again.");
});

test("how the website comes back names the Backups page only to who can restore there", () => {
  const own = api.afterUpdateWords(true, "your host"), asks = api.afterUpdateWords(false, "Example Hosting (your host)");
  assert.deepEqual(Object.keys(own), Object.keys(asks));
  for (const key of Object.keys(own)) {
    assert.match(own[key], /Backups page/, key);
    assert.doesNotMatch(asks[key], /Backups page/, key);
  }
  assert.match(asks.failed, /Ask Example Hosting \(your host\) to restore the one taken just before the update\./);
});

// What the Overview read of the website's backups.
const job = (change) => ({ kind: "update", status: "succeeded", started_at: "2027-01-02T10:00:00Z", finished_at: "2027-01-02T10:05:00Z", actor: "customer:alice", snapshot: "e".repeat(64), message: "WordPress was updated.", ...change });
const broke = job({ status: "failed", step: "home page", message: "WordPress was updated, but the home page no longer answers (HTTP 500)." });
const at = (time) => new Date(`2027-01-02T${time}:00Z`);

test("after a reload a running update is followed, and a result is announced for an hour, then a line", () => {
  const read = (change) => ({ running: null, last_restore: null, ...change });
  const view = (change, now = at("10:10")) => api.updateView(read(change), now);
  assert.deepEqual(api.updateView(undefined), { kind: "none" });
  assert.deepEqual([view({}), view({ last_update: null })], [{ kind: "none" }, { kind: "none" }], "an older server, and no update yet");
  const running = { kind: "update", started_at: "2027-01-02T10:08:00Z", actor: "customer:alice" };
  assert.deepEqual(view({ running, last_update: broke }), { kind: "running", job: running }, "not the last one's result");
  assert.equal(view({ running: { ...running, kind: "backup" }, last_update: broke }).kind, "result", "another job is not an update");
  for (const result of [job(), broke]) {
    assert.deepEqual(view({ last_update: result }), { kind: "result", result });
    assert.equal(view({ last_update: result }, at("11:04")).kind, "result");
    assert.deepEqual(view({ last_update: result }, at("11:05")), { kind: "quiet", result });
    assert.equal(view({ last_update: result }, new Date("2027-01-09T10:04:00Z")).kind, "quiet");
    assert.equal(view({ last_update: result }, new Date("2027-01-09T10:05:00Z")).kind, "none", "the backup before it is no longer kept");
    // This computer's clock is behind the server's.
    assert.equal(view({ last_update: result }, at("09:00")).kind, "result");
  }
  // The website went back from it: nothing advises restoring once more.
  const restore = { ...job({ kind: "restore", what: "both" }), started_at: "2027-01-02T10:06:00Z", finished_at: "2027-01-02T10:08:00Z" };
  assert.equal(view({ last_update: broke, last_restore: restore }).kind, "none");
  for (const other of [{ status: "failed" }, { what: "item" }, { started_at: "2027-01-02T09:00:00Z" }]) assert.equal(view({ last_update: broke, last_restore: { ...restore, ...other } }).kind, "result", JSON.stringify(other));
});

test("until the server has answered, the page says that the update is starting, not that the backup is under way", () => {
  assert.doesNotMatch(api.updateProgress("starting"), /backing up/i);
  assert.match(api.updateProgress("starting"), /keep this page open/i);
  assert.equal(api.updateProgress("running"), api.updatingLabel);
});

test("the backup is the way back only from an update that may have changed something", () => {
  assert.equal(api.mayHaveChanged(broke), true);
  assert.equal(api.mayHaveChanged({ ...broke, unchanged: true }), false, "busy, invalid, no WordPress, no WP-CLI");
  assert.equal(api.mayHaveChanged({ ...broke, snapshot: undefined }), false, "its backup failed");
  assert.equal(api.mayHaveChanged(job()), false);
});

test("the section's words are translated, and what it decides does not hang on them", () => {
  setCatalog("hi", JSON.parse(read("../locales/hi.json")));
  try {
    const none = { core: [], plugins: [], themes: [] }, one = { ...none, plugins: [due.plugins[0]] };
    assert.notEqual(api.updatesSummary(none), "Up to date");
    assert.deepEqual([api.updatesDue(none), api.updatesDue(one), api.updatesDue(due)], [0, 1, 3]);
    assert.match(api.updateList(due), /^WordPress 6\.8\.1 और 2 plugins$/);
    assert.doesNotMatch(api.afterUpdateWords(true, "host").failed, /^The backup/);
  } finally { setCatalog("en"); }
});
