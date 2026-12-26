// One file or folder out of a backup: the names and words, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./backup-file.ts", import.meta.url), "utf8");
const lib = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);
const entry = (type) => ({ state: "there", entry: { name: "x", type, size: 1, mode: "0644", modified: "" } });

test("the copy's proposed name keeps the extension and is free", () => {
  const day = "2026-11-24";
  assert.equal(lib.copyNameFor("index.php", "file", day, new Set()), "index-backup-2026-11-24.php");
  assert.equal(lib.copyNameFor(".htaccess", "file", day, new Set()), ".htaccess-backup-2026-11-24");
  assert.equal(lib.copyNameFor("README", "file", day, new Set()), "README-backup-2026-11-24");
  assert.equal(lib.copyNameFor("my.theme", "folder", day, new Set()), "my.theme-backup-2026-11-24");
  assert.equal(lib.copyNameFor("index.php", "file", day, new Set(["index-backup-2026-11-24.php", "index-backup-2026-11-24-2.php"])), "index-backup-2026-11-24-3.php");
  const long = lib.copyNameFor(`${"م".repeat(125)}.html`, "file", day, new Set());
  assert.ok(new TextEncoder().encode(long).length <= 255 && long.endsWith("-backup-2026-11-24.html") && !long.includes("\ufffd"), long);
});

test("the backup's day is the server's", () => {
  assert.equal(lib.backupDay("2026-11-23T22:31:04.123456789Z", "Asia/Dubai"), "2026-11-24");
  assert.equal(lib.backupDay("2026-11-23T22:31:04Z", "UTC"), "2026-11-23");
  assert.equal(lib.backupDay("2026-11-23T22:31:04Z", "not a zone"), "2026-11-23");
});

test("what comes back only with something else says so", () => {
  assert.equal(lib.whyNotAlone("public_html/index.php", "file"), "");
  assert.equal(lib.whyNotAlone("public_html/wp-content", "folder"), "");
  assert.equal(lib.whyNotAlone("mail", "folder"), "");
  for (const [path, type] of [["public_html", "folder"], [".lsns", "folder"], [".lsns/tmp", "folder"], ["public_html/current", "link"], ["public_html/socket", "other"]]) assert.ok(lib.whyNotAlone(path, type), path);
});

test("a file never replaces a folder, and the words say what is replaced", () => {
  assert.equal(lib.whyNotHere({ type: "file" }, entry("file")), "");
  assert.equal(lib.whyNotHere({ type: "file" }, { state: "free" }), "");
  assert.equal(lib.whyNotHere({ type: "file" }, { state: "unknown" }), "");
  assert.equal(lib.whyNotHere({ type: "file" }, entry("folder")), "The website has a folder under this name now, which a file cannot replace.");
  assert.equal(lib.whyNotHere({ type: "folder" }, entry("link")), "The website has a link under this name now, which a folder cannot replace.");
  assert.match(lib.hereEffect({ type: "file" }, entry("file")), /backed up as it is now\. Then this file replaces/);
  assert.match(lib.hereEffect({ type: "folder" }, entry("folder")), /Files added since the backup stay/);
  assert.match(lib.hereEffect({ type: "file" }, { state: "free" }), /put back where it was/);
});
