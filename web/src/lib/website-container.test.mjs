// An app in a container, the panel's pure pieces: what the form sends, what
// the page says of each state, how a refusal finds its field, and that no
// value of a variable is kept or repeated. No server, no state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const formatURL = moduleURL(read("./format.ts"));
const sitesURL = moduleURL('export const validSession = (v) => typeof v === "object" && v !== null && typeof v.csrf_token === "string";');
const websitesURL = moduleURL('export const validAccountId = (v) => /^[a-f0-9]{32}$/.test(v);');
const c = await import(moduleURL(read("./website-container.ts").replace('"./format"', JSON.stringify(formatURL)).replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./websites-api"', JSON.stringify(websitesURL))));
const routes = JSON.parse(read("./customer-routes.json"));
const go = read("../../../internal/api/website_container.go");

const id = "a".repeat(32);
const status = (over = {}) => ({ state: "running", since: "2026-12-27T12:00:00Z", restarts: 0, exit_status: 0, listens: true, ports: [3000], ...over });
const app = (over = {}) => ({ account_id: id, offered: true, set_up: true, editable: true, revision: 4, image: "docker.io/library/node:24-alpine", image_id: "b".repeat(64), port: 3000, command: "node /data/server.js", env_names: ["API_KEY", "MODE"], working: "", working_image: "", unfinished: "", status: status(), ...over });
const none = (over = {}) => app({ set_up: false, revision: 0, image: "", image_id: "", port: 0, command: "", env_names: [], status: status({ state: "", since: "", listens: false, ports: [] }), ...over });
const draft = (over = {}) => ({ image: " node:24-alpine ", port: " 3000 ", command: " node server.js ", env: [], ...over });
const row = (key, name, value, saved = false) => ({ key, name, value, saved });

test("the form sends what was typed, and a kept variable by its name alone", () => {
  const { input, rows, ok } = c.readDraft(draft({ env: [row(0, "API_KEY", "", true), row(1, "MODE", "new", true), row(2, "", ""), row(7, " DEBUG ", " 1 ")] }));
  assert.ok(ok);
  assert.deepEqual(input, { image: "node:24-alpine", port: 3000, command: "node server.js", env: [{ name: "API_KEY" }, { name: "MODE", value: "new" }, { name: "DEBUG", value: " 1 " }] });
  assert.deepEqual(rows, [0, 1, 7], "the empty row is not sent, so the server's third variable is the row with key 7");
  // A form that opens on an app sends back the same app.
  const same = c.readDraft(c.draftOf(app()));
  assert.deepEqual([same.ok, same.input], [true, { image: app().image, port: 3000, command: app().command, env: [{ name: "API_KEY" }, { name: "MODE" }] }]);
  assert.deepEqual(c.draftOf(none()), { image: "", port: "", command: "", env: [] });
});

test("each field says what is missing", () => {
  const wrong = (over) => { const r = c.readDraft(draft(over)); assert.equal(r.ok, false); return r.problems; };
  assert.match(wrong({ image: " " }).image, /Enter the image/);
  for (const port of ["", "0", "65536", "80a", "-1", "3000.5", "03000", "1e3"]) assert.match(wrong({ port }).port, /1 to 65535/, port);
  for (const port of ["1", "80", "65535"]) assert.ok(c.readDraft(draft({ port })).ok, port);
  assert.match(wrong({ env: [row(3, "", "x")] }).env[3], /name/);
  for (const name of ["A-B", "1A", "A B", "A=B"]) assert.match(wrong({ env: [row(3, name, "x")] }).env[3], /letters, digits and _/, name);
  assert.match(wrong({ env: [row(1, "A", "x"), row(2, "A", "y")] }).env[2], /A is in the list twice/);
  assert.match(wrong({ env: [row(1, "A", "")] }).env[1], /Enter a value for A/);
  // No message repeats a value.
  assert.doesNotMatch(JSON.stringify(wrong({ env: [row(1, "A", "hush"), row(2, "A", "hush"), row(3, "1A", "hush")] })), /hush/);
});

test("the state in words, for every state the server has", () => {
  const states = /State\s+string\s+`json:"state" enum:"([^"]*)"/.exec(go)?.[1].split(",");
  assert.deepEqual(states, ["", "running", "starting", "failing", "given_up", "stopped", "suspended"]);
  const say = (over) => c.containerStatus(app({ status: status(over) }));
  assert.deepEqual(say({}), { tone: "success", label: "Running" });
  assert.equal(say({ listens: false, ports: [8080] }).tone, "warning");
  assert.match(say({ listens: false, ports: [8080] }).hint, /port 3000\. It listens on port 8080\./);
  assert.match(say({ listens: false, ports: [80, 443] }).hint, /ports 80, 443/);
  // One that has just started is not at fault yet.
  const since = Date.parse(status().since), early = (over, ms) => c.containerStatus(app({ status: status({ listens: false, ports: [], ...over }) }), since + ms);
  assert.deepEqual([early({}, 5_000).label, early({}, 5_000).tone], ["Starting", "info"]);
  assert.match(early({}, 5_000).hint, /not listen on port 3000 yet/);
  assert.equal(early({}, 90_000).tone, "warning");
  assert.equal(early({}, -3_600_000).tone, "warning", "this computer's clock is behind");
  assert.equal(early({ ports: [8080] }, 5_000).tone, "warning", "it listens, on another port");
  assert.match(say({ state: "failing", restarts: 3, exit_status: 12 }).hint, /3 times, .* status 12/);
  assert.match(say({ state: "failing", restarts: 1 }).hint, /again once/);
  assert.match(say({ state: "given_up", restarts: 300 }).hint, /300 times, then stopped trying\..*Press Start/);
  assert.doesNotMatch(c.containerStatus(app({ editable: false, status: status({ state: "given_up" }) })).hint, /Press Start/, "a customer has no such button");
  for (const state of states.slice(1)) assert.ok(say({ state }).label, state);
  // Only one that answers visitors is green.
  assert.deepEqual(states.slice(1).filter((state) => say({ state }).tone === "success"), ["running"]);
});

test("what the page offers", () => {
  const on = (a, state = "active") => Object.entries(c.offers(a, state)).filter(([, v]) => v).map(([k]) => k);
  assert.deepEqual(on(none()), ["set"]);
  assert.deepEqual(on(app()), ["set", "stop", "newest", "remove"]);
  assert.deepEqual(on(app({ status: status({ state: "failing" }) })), ["set", "stop", "newest", "remove"]);
  assert.deepEqual(on(app({ status: status({ state: "stopped" }) })), ["set", "start", "newest", "remove"]);
  assert.deepEqual(on(app({ status: status({ state: "given_up" }) })), ["set", "start", "stop", "newest", "remove"]);
  assert.deepEqual(on(app({ unfinished: "remove" })), ["set", "stop", "newest", "remove"], "what is half done can be tried again");
  assert.deepEqual(on(app({ offered: false })), ["stop", "remove"], "without --containers an app can still be stopped and removed");
  for (const [a, state] of [[app({ editable: false }), "active"], [app({ working: "set" }), "active"], [app(), "suspended"], [app(), "recovery_required"]]) assert.deepEqual(on(a, state), []);
});

test("every change has its words", () => {
  const workings = /Working\s+string\s+`json:"working" enum:"([^"]*)"/.exec(go)?.[1].split(",");
  assert.deepEqual(workings, ["", "set", "start", "stop", "newest", "remove"]);
  for (const working of workings.slice(1)) {
    assert.ok(c.workingText(working, "x"), working);
    assert.ok(c.doneText(working, app(), app({ image_id: "c".repeat(64) }), "a.example"), working);
    assert.ok(c.whatFailed[working], working);
  }
  assert.equal(c.workingText("", ""), "");
  assert.match(c.doneText("start", app(), app({ status: status({ listens: false }) }), "a.example"), /once it listens/);
  assert.match(c.doneText("newest", app(), app(), "a.example"), /already/);
  assert.doesNotMatch(c.doneText("newest", app(), app({ image_id: "c".repeat(64) }), "a.example"), /already/);
  // A stopped app does not run after it, and is not said to.
  for (const image_id of [app().image_id, "c".repeat(64)]) assert.match(c.doneText("newest", app(), app({ image_id, status: status({ state: "stopped" }) }), "a.example"), /stays stopped/);
  // One that is half done is named as its button is.
  const buttons = read("../websites/ContainerSection.tsx");
  assert.deepEqual(/Unfinished\s+string\s+`json:"unfinished" enum:"([^"]*)"/.exec(go)?.[1].split(","), workings);
  for (const unfinished of workings.slice(1)) {
    for (const set_up of [true, false]) {
      const name = /"([^"]+)"/.exec(c.unfinishedText(app({ unfinished, set_up })))[1];
      assert.ok(buttons.includes(`/>${name}</`), name);
    }
  }
  assert.equal(c.unfinishedText(app()), "");
});

test("an answer that is not the contract is refused", () => {
  assert.deepEqual(c.parseContainer(app()), app());
  assert.deepEqual(c.parseContainer(none()), none());
  // What the page does not know does not get in: a value least of all.
  assert.deepEqual(c.parseContainer({ ...app(), env: [{ name: "API_KEY", value: "hush" }] }), app());
  for (const over of [{ account_id: "x" }, { offered: 1 }, { set_up: "yes" }, { editable: undefined }, { revision: -1 }, { port: 0 }, { port: "3000" }, { image: "" }, { env_names: null }, { env_names: [1] }, { working: "pull" }, { unfinished: "pull" }, { unfinished: undefined }, { status: undefined }, { status: status({ state: "" }) }, { status: status({ state: "odd" }) }, { status: status({ ports: "80" }) }, { status: status({ listens: 1 }) }]) assert.equal(c.parseContainer({ ...app(), ...over }), undefined, JSON.stringify(over));
  assert.deepEqual(c.parseContainerLog({ lines: [{ at: "2026-12-27T12:00:00Z", text: "x" }] }), [{ at: "2026-12-27T12:00:00Z", text: "x" }]);
  for (const v of [null, {}, { lines: [{ at: 1, text: "x" }] }, { lines: ["x"] }]) assert.equal(c.parseContainerLog(v), undefined);
});

test("a refusal goes to its field, and the rest under Technical details", () => {
  const error = c.refusal("set", 422, { detail: "The form has something that cannot be used.", errors: [
    { location: "body.image", message: "Add the version." }, { location: "body.port", message: "Wrong port." }, { location: "body.command", message: "A quote." },
    { location: "body.env[1]", message: "Enter a value for B." }, { location: "body.env[9]", message: "No such row." }, { message: "account service: x" },
  ] }, "POST /x", [4, 7]);
  assert.deepEqual(error.fields, { image: "Add the version.", port: "Wrong port.", command: "A quote.", env: { 7: "Enter a value for B." } });
  assert.equal(error.technical, "POST /x returned HTTP 422\nNo such row.\naccount service: x");
  assert.equal(error.why, "The form has something that cannot be used.");
  assert.match(c.refusal("stop", 500, undefined, "POST /x").next, /Reload the page/);
  assert.match(c.refusal("read", 401, {}, "GET /x").why, /sign-in has ended/);
});

test("requests: the session's token, the revision, and no answer is not a success", async () => {
  const sent = [];
  let answer = () => ({ status: 200, body: app() });
  globalThis.fetch = async (url, options) => {
    sent.push([options.method, url, options.headers["X-CSRF-Token"], options.body && JSON.parse(options.body)]);
    if (url === "/api/v1/session") return new Response(JSON.stringify({ authenticated: true, csrf_token: "t" }));
    const { status: code, body } = answer(url);
    return new Response(JSON.stringify(body), { status: code });
  };
  const base = `/api/v1/websites/sites/${id}/container`;
  await c.setContainer(id, c.readDraft(draft()).input, 4);
  assert.deepEqual(sent.at(-1), ["POST", base, "t", { image: "node:24-alpine", port: 3000, command: "node server.js", env: [], expected_revision: 4 }]);
  for (const action of ["start", "stop", "newest"]) { await c.changeContainer(id, action, 5); assert.deepEqual(sent.at(-1), ["POST", `${base}/${action}`, "t", { expected_revision: 5 }]); }
  // An answer that still has the app is not a removal, and one without it is not a start.
  await assert.rejects(c.changeContainer(id, "remove", 5), /could not confirm/);
  answer = () => ({ status: 200, body: none() });
  await c.changeContainer(id, "remove", 5);
  await assert.rejects(c.changeContainer(id, "start", 5), /could not confirm/);
  answer = () => ({ status: 200, body: app({ account_id: "f".repeat(32) }) });
  await assert.rejects(c.getContainer(id), /could not be loaded/);
  const before = sent.length;
  await assert.rejects(c.getContainer("nope"), (e) => e.status === 404);
  assert.equal(sent.length, before);
});

test("a customer reads the app and its log, and changes nothing", () => {
  const own = Object.entries(routes).filter(([route]) => /\/\{account_id\}\/container(\/|$)/.test(route));
  assert.deepEqual(own.filter(([, who]) => who === "ownWebsite").map(([route]) => route), [c.containerRoutes.read, `${c.containerRoutes.read}/log`]);
  assert.equal(own.filter(([route, who]) => route.startsWith("POST ") && who === "adminOnly").length, 5);
  assert.equal(own.length, 7);
});
