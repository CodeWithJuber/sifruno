// The ceilings of AI help that raises PHP limits by itself: what the form
// starts with and what it sends, with synthetic answers; no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const settingsURL = moduleURL(read("./php-settings-api.ts").replace('"./sites-api"', JSON.stringify(moduleURL(read("./sites-api.ts")))));
const api = await import(moduleURL(read("./ai-ceilings.ts").replace('"./php-settings-api"', JSON.stringify(settingsURL))));

const names = ["memory_limit", "post_max_size", "max_execution_time", "max_input_time", "max_input_vars"];
const plain = { memory_limit: ["128M", "", "512M"], post_max_size: ["8M", "", "128M"], max_execution_time: ["30", "", "300"], max_input_time: ["", "", "300"], max_input_vars: ["1000", "", "5000"] };
// Each limit as [now, ceiling, most].
const site = (over = {}) => ({ limits: names.map((name) => { const [now, ceiling, most] = over[name] ?? plain[name]; return { name, now, ceiling, most }; }) });

test("the first time, each field starts with the most it can have", () => {
  assert.deepEqual(api.startCeilings(site()), { memory_limit: "512M", post_max_size: "128M", max_execution_time: "300", max_input_vars: "5000" });
  assert.deepEqual(api.keptCeilings(site()), {});
});

test("after that each starts with what was agreed to, and a limit that was left empty stays empty", () => {
  const again = site({ memory_limit: ["128M", "256M", "512M"], max_execution_time: ["30", "120", "90"] });
  assert.deepEqual(api.startCeilings(again), { memory_limit: "256M", post_max_size: "", max_execution_time: "90", max_input_vars: "" });
  // Agreed to as it stands, it allows no more than before.
  assert.deepEqual(api.ceilingsToSave(again, api.startCeilings(again)), { ceilings: { memory_limit: "256M", max_execution_time: "90" }, wrong: {} });
});

test("a ceiling whose limit cannot go higher now has no field, and is not lost by a save", () => {
  const full = site({ memory_limit: ["512M", "512M", "512M"], post_max_size: ["8M", "64M", "128M"], max_input_time: ["", "120", "300"] });
  assert.deepEqual(api.startCeilings(full), { post_max_size: "64M", max_execution_time: "", max_input_vars: "" });
  assert.deepEqual(api.ceilingsToSave(full, { post_max_size: "32m" }).ceilings, { memory_limit: "512M", max_input_time: "120", post_max_size: "32M" });
  // Held to what can be saved now, and left out when nothing can.
  assert.deepEqual(api.keptCeilings(site({ memory_limit: ["256M", "512M", "256M"], max_input_vars: ["1000", "3000", ""] })), { memory_limit: "256M" });
  // Every field emptied: the others stay.
  assert.deepEqual(api.ceilingsToSave(full, {}), { ceilings: { memory_limit: "512M", max_input_time: "120" }, wrong: {} });
});

test("no limit that can go higher is no error in the form", () => {
  const none = site({ memory_limit: ["512M", "512M", "512M"], post_max_size: ["128M", "", "128M"], max_execution_time: ["300", "", "300"], max_input_vars: ["5000", "", "5000"] });
  assert.equal(none.limits.some(api.canRise), false);
  assert.deepEqual(api.ceilingsToSave(none, {}), { ceilings: { memory_limit: "512M" }, wrong: {} });
  const nothing = site(Object.fromEntries(names.map((name) => [name, ["", "", ""]])));
  assert.deepEqual([api.startCeilings(nothing), api.ceilingsToSave(nothing, {})], [{}, { ceilings: {}, wrong: {} }]);
});

test("what is typed is checked before it is sent", () => {
  assert.deepEqual(api.ceilingsToSave(site(), {}).wrong, { memory_limit: "Enter a ceiling for at least one limit." });
  const { wrong } = api.ceilingsToSave(site(), { memory_limit: "1G", post_max_size: "8M", max_execution_time: "-1", max_input_vars: " 3000 " });
  assert.deepEqual(Object.keys(wrong), ["memory_limit", "post_max_size", "max_execution_time"]);
  assert.match(wrong.memory_limit, /at most 512M here/);
  assert.match(wrong.post_max_size, /has 8M already/);
  assert.match(wrong.max_execution_time, /whole seconds/);
});
