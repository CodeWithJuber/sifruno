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
const api = await import(moduleURL(read("./wordpress-updates-api.ts")));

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
