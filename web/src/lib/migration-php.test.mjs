// The PHP version a moved website runs here: the answer's shape, the summary's line and what the move's start sends; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const php = await import(moduleURL(readFileSync(new URL("./migration-php.ts", import.meta.url), "utf8")));

const plan = (change = {}) => ({ php: "7.4", php_exact: true, php_installed: false, php_nearest: "8.3", ...change });

test("a site's PHP plan is read, and a server from before PHP versions sends none", () => {
  assert.deepEqual(php.parseMovePhp({ ...plan(), user: "shop", extra: 1 }), plan());
  assert.deepEqual(php.parseMovePhp(plan({ php_nearest: "" })), plan({ php_nearest: "" }));
  assert.equal(php.parseMovePhp({ user: "shop", domain: "shop.example.com" }), undefined);
  for (const bad of [plan({ php: "7" }), plan({ php: "7.4.33" }), plan({ php_exact: "yes" }), plan({ php_installed: 1 }), plan({ php_nearest: "latest" }), plan({ php_nearest: undefined }), null, []]) {
    assert.equal(php.parseMovePhp(bad), undefined, JSON.stringify(bad));
  }
});

test("the summary's line names the old version, the copy's and whether this server has it", () => {
  assert.equal(php.phpLine(plan(), "ea-php74"), "The old site runs PHP 7.4 (ea-php74). PHP 7.4 is not installed on this server yet.");
  assert.equal(php.phpLine(plan({ php: "8.1", php_installed: true }), "ea-php81"), "The old site runs PHP 8.1 (ea-php81). PHP 8.1 is installed on this server.");
  assert.equal(php.phpLine(plan({ php_exact: false }), "ea-php56"), "The old server runs ea-php56; this server runs 7.4 to 8.4, so the copy runs PHP 7.4. PHP 7.4 is not installed on this server yet.");
  assert.equal(php.phpLine(plan({ php: "8.3", php_exact: false, php_installed: true }), ""), "The old server does not name its version, so the copy runs PHP 8.3. PHP 8.3 is installed on this server.");
});

test("the move's start sends a choice only for a version that is not installed", () => {
  assert.equal(php.phpChoiceFor(undefined, "nearest"), undefined);
  assert.equal(php.phpChoiceFor(plan({ php_installed: true }), "nearest"), undefined);
  assert.equal(php.phpChoiceFor(plan(), "install"), "install");
  assert.equal(php.phpChoiceFor(plan(), "nearest"), "nearest");
  // With nothing installed to use instead, the version is installed.
  assert.equal(php.phpChoiceFor(plan({ php_nearest: "" }), "nearest"), "install");
});
