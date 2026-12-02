// Which PHP versions the New website form offers and how it marks each, from the server's PHP status; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const php = await import(moduleURL(readFileSync(new URL("./new-website-php.ts", import.meta.url), "utf8")));

const offered = ["8.1", "8.2", "8.3", "8.4"];
const fresh = { installed: ["8.3"], installable: ["7.4", "8.0", "8.1", "8.2", "8.4"], installing: "" };
const labels = (status) => php.phpOptions(offered, status).map((o) => o.label);

test("a fresh server: 8.3 is a plain choice and the others install first", () => {
  assert.deepEqual(labels(fresh), ["PHP 8.1 (installs first)", "PHP 8.2 (installs first)", "PHP 8.3", "PHP 8.4 (installs first)"]);
  assert.deepEqual(php.phpOptions(offered, fresh).map((o) => o.state), ["installs-first", "installs-first", "installed", "installs-first"]);
  assert.ok(php.phpOptions(offered, fresh).every((o) => !o.disabled));
});

test("a version being installed shows as installing, and one the server cannot install is not offered as a choice", () => {
  const status = { installed: ["8.3"], installable: ["8.1", "8.4"], installing: "8.4" };
  const options = php.phpOptions(offered, status);
  assert.deepEqual(options.map((o) => o.label), ["PHP 8.1 (installs first)", "PHP 8.2 (cannot be installed here)", "PHP 8.3", "PHP 8.4 (installing now)"]);
  assert.deepEqual(options.map((o) => o.disabled), [false, true, false, false]);
});

test("without the status, the form offers today's list unmarked", () => {
  assert.deepEqual(labels(undefined), ["PHP 8.1", "PHP 8.2", "PHP 8.3", "PHP 8.4"]);
  assert.ok(php.phpOptions(offered, undefined).every((o) => o.state === "unknown" && !o.disabled));
});

test("the default is 8.3 when installed, else the newest installed version, else 8.3", () => {
  assert.equal(php.defaultPhp(offered, fresh, "8.3"), "8.3");
  assert.equal(php.defaultPhp(offered, { ...fresh, installed: ["8.1", "8.2", "8.3", "8.4"] }, "8.3"), "8.3");
  assert.equal(php.defaultPhp(offered, { ...fresh, installed: ["7.4", "8.1", "8.2"] }, "8.3"), "8.2");
  assert.equal(php.defaultPhp(offered, { ...fresh, installed: ["8.4", "8.1"] }, "8.3"), "8.4");
  // Installed versions the form does not offer for a new website do not count.
  assert.equal(php.defaultPhp(offered, { ...fresh, installed: ["7.4"] }, "8.3"), "8.3");
  assert.equal(php.defaultPhp(offered, { ...fresh, installed: [] }, "8.3"), "8.3");
  assert.equal(php.defaultPhp(offered, undefined, "8.3"), "8.3");
});

test("the form keeps the person's own choice while it can be used, and otherwise takes the default", () => {
  const only82 = { installed: ["8.2"], installable: ["8.1", "8.3", "8.4"], installing: "" };
  // Not chosen: the default follows the status.
  assert.equal(php.settlePhp("8.3", false, offered, only82, "8.3"), "8.2");
  // Chosen (typed, or restored by Back to the form): kept, even when it installs first.
  assert.equal(php.settlePhp("8.4", true, offered, only82, "8.3"), "8.4");
  // A choice the server cannot install, or one the form does not offer, is replaced.
  assert.equal(php.settlePhp("8.1", true, offered, { ...only82, installable: [] }, "8.3"), "8.2");
  assert.equal(php.settlePhp("7.4", true, offered, only82, "8.3"), "8.2");
  // Without the status nothing changes.
  assert.equal(php.settlePhp("8.4", true, offered, undefined, "8.3"), "8.4");
  assert.equal(php.settlePhp("8.3", false, offered, undefined, "8.3"), "8.3");
});

test("the hint under the field says what the chosen version means", () => {
  const options = php.phpOptions(offered, { installed: ["8.3"], installable: ["8.1", "8.2", "8.4"], installing: "8.2" });
  const pick = (v) => options.find((o) => o.version === v);
  assert.equal(php.phpHint(pick("8.4"), false, "wordpress"), "Not installed yet: the setup installs it first (a few minutes).");
  assert.equal(php.phpHint(pick("8.2"), false, "php"), "Being installed now: the setup waits for it.");
  assert.equal(php.phpHint(pick("8.3"), false, "wordpress"), "8.3 suits most WordPress sites");
  assert.equal(php.phpHint(pick("8.3"), false, "php"), "You can change it later");
  assert.equal(php.phpHint(php.phpOptions(offered, undefined)[3], true, "wordpress"), "Installed versions could not be checked. A missing one installs first.");
  assert.equal(php.phpHint(php.phpOptions(offered, undefined)[3], false, "php"), "You can change it later");
});
