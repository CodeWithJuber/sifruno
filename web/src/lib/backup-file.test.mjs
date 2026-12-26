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
  // The server puts a file in the place of a link, so the page offers it.
  assert.equal(lib.whyNotHere({ type: "file" }, entry("link")), "");
  assert.equal(lib.whyNotHere({ type: "file" }, entry("other")), "The website has something else under this name now, which a file cannot replace.");
  assert.match(lib.hereEffect({ type: "file" }, entry("link")), /Then this file replaces the link there now\. What the link points to stays as it is\.$/);
  assert.match(lib.hereEffect({ type: "file" }, entry("file")), /backed up as it is now\. Then this file replaces/);
  assert.match(lib.hereEffect({ type: "folder" }, entry("folder")), /Files added since the backup stay/);
  assert.match(lib.hereEffect({ type: "file" }, { state: "free" }), /put back where it was/);
});

// The server refuses to restore the home folder or public_html by itself, so
// the note there never says to.
test("a folder shown in part says how to get the rest, in a way the server allows", () => {
  assert.equal(lib.partialListNote("public_html", { truncated: false, skipped: 0 }), "");
  for (const path of ["", "public_html"]) {
    const both = lib.partialListNote(path, { truncated: true, skipped: 2 });
    assert.doesNotMatch(both, /estore the folder/, path);
    assert.match(both, /more names than can be shown here\. Open a folder shown here to restore something inside it\. To get the rest, use Restore beside the backup and choose Files/);
    assert.match(both, /2 names are not shown, because the panel cannot use them\. To get them back, use Restore beside the backup/);
  }
  assert.equal(lib.partialListNote("public_html/uploads", { truncated: true, skipped: 0 }), "This folder holds more names than can be shown here. Go back and restore the folder as a copy to get the rest.");
  assert.equal(lib.partialListNote("mail", { truncated: false, skipped: 1 }), "1 name is not shown, because the panel cannot use it. Go back and restore the folder to get it back.");
  assert.match(lib.partialListNote("mail", { truncated: false, skipped: 1200 }, (n) => n.toLocaleString("en-US")), /^1,200 names are/);
});
