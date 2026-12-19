// Copy's pure pieces: which rows offer it, what the destination dialog
// checks and says, and the line that says what happened. No server, no state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const formatURL = moduleURL(read("./format.ts"));
const filesURL = moduleURL(read("./files-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const c = await import(moduleURL(read("./files-copy.ts").replaceAll('"./files-api"', JSON.stringify(filesURL)).replaceAll('"./format"', JSON.stringify(formatURL))));

const when = "2026-11-24T10:00:00.5Z";
const entry = (name, type = "file") => ({ name, type, size: type === "file" ? 10 : 0, mode: "0644", modified: when });
const plain = (s) => s.replaceAll("\u00a0", " ");
const result = (change = {}) => ({ to: "backup", files: 214, folders: 31, bytes: 40 << 20, links: 0, special: 0, unusable: 0, ...change });

test("a file or folder offers Copy, except in OpenLiteSpeed's folder", () => {
  assert.equal(c.canCopy(entry("index.php"), "public_html/index.php"), true);
  assert.equal(c.canCopy(entry("blog", "folder"), "public_html/blog"), true);
  assert.equal(c.canCopy(entry("public_html", "folder"), "public_html"), true);
  assert.equal(c.canCopy(entry(".lsns", "folder"), ".lsns"), false);
  assert.equal(c.canCopy(entry("sess", "file"), ".lsns/tmp/sess"), false);
  assert.equal(c.canCopy(entry("to-site", "link"), "to-site"), false);
  assert.equal(c.canCopy(entry("fifo", "other"), "fifo"), false);
});

test("a copy to the same folder, a locked one, or of too much is blocked", () => {
  assert.deepEqual(c.checkCopy("public_html", [], "backup").blocked, { why: "Nothing is ticked.", next: "Tick the files and folders to copy first." });
  const same = c.checkCopy("public_html", ["blog"], "public_html");
  assert.equal(same.blocked.why, "It is already in /public_html, and a copy never replaces anything.");
  assert.equal(same.blocked.next, "Choose another folder.");
  assert.match(c.checkCopy("", ["a", "b"], "").blocked.why, /^They are already in the home folder/);
  assert.match(c.checkCopy("public_html", ["blog"], ".lsns/tmp").blocked.why, /^\/\.lsns\/tmp is locked/);
  assert.match(c.checkCopy(".lsns", ["tmp"], "backup").blocked.why, /^\/\.lsns is locked/);
  assert.match(c.checkCopy("public_html", ["blog"], "locked", new Set(), "the platform made it.").blocked.why, /locked: the platform made it\.$/);
  const many = Array.from({ length: 1001 }, (_, i) => `n${i}`);
  assert.match(c.checkCopy("public_html", many, "backup").blocked.why, /1000 names/);
  assert.equal(c.checkCopy("public_html", many.slice(0, 1000), "backup").blocked, undefined);
});

test("ticked names that cannot go there are named, so they can be left out", () => {
  const check = c.checkCopy("public_html", ["blog", "notes.txt", "index.php"], "public_html/blog/css", new Set(["notes.txt"]));
  assert.equal(check.blocked, undefined);
  assert.deepEqual(check.refusals, [
    { name: "blog", why: "blog: a folder cannot be copied into itself or into a folder inside it." },
    { name: "notes.txt", why: "notes.txt: /public_html/blog/css already has a file or folder with this name, and a copy never replaces one." },
  ]);
  // A folder named .lsns goes neither out of the home nor into it.
  assert.equal(c.checkCopy("public_html/old", [".lsns"], "").refusals[0].name, ".lsns");
  assert.equal(c.checkCopy("", [".lsns"], "backup").refusals[0].name, ".lsns");
  assert.deepEqual(c.checkCopy("public_html/old", [".lsns"], "public_html").refusals, []);
  assert.deepEqual(c.checkCopy("public_html", ["blog"], "backup", new Set(["css"])).refusals, []);
});

test("the dialog says what a copy does before anything is sent", () => {
  assert.equal(c.copyTitle([entry("index.php")], "1 file"), "Copy index.php");
  assert.equal(c.copyTitle([entry("a"), entry("b", "folder")], "1 file and 1 folder"), "Copy 1 file and 1 folder");
  assert.equal(c.copySummary(1, ""), "Copy 1 entry into the home folder.");
  assert.equal(c.copySummary(1200, "backup", (n) => n.toLocaleString("en")), "Copy 1,200 entries into /backup.");
  const effects = c.copyEffects("backup", "public_html", 2);
  assert.equal(effects[0], "The originals stay where they are.");
  assert.match(effects[1], /never followed/);
  assert.match(effects[2], /nothing is left behind/);
  assert.equal(effects[3], "The copies go into public_html, so anyone may be able to open them at the website's address.");
  assert.equal(c.copyEffects("public_html", "public_html/blog", 1).length, 3);
  assert.equal(c.copyButton, "Copy here");
});

test("the line after a copy says what was copied and what was left out", () => {
  assert.equal(plain(c.copyResultSummary(result())), "Copied 214 files and 31 folders (40 MiB) into /backup.");
  assert.equal(plain(c.copyResultSummary(result({ to: "", files: 1, folders: 0, bytes: 12 }))), "Copied 1 file (12 B) into the home folder.");
  assert.equal(c.copyResultSummary(result({ files: 0, folders: 2, bytes: 0 })), "Copied 2 folders into /backup.");
  assert.equal(plain(c.copyResultSummary(result({ links: 1, special: 2, unusable: 1 }))),
    "Copied 214 files and 31 folders (40 MiB) into /backup. 1 link was left out. 2 devices, pipes or sockets were left out. 1 name the file manager cannot show was left out; use SFTP for it.");
  assert.equal(c.copyResultSummary(result({ files: 0, folders: 0, bytes: 0, links: 1 })), "Nothing was copied into /backup: there was only what a copy leaves out. 1 link was left out.");
  assert.equal(c.copyNeedsAttention(result()), false);
  assert.equal(c.copyNeedsAttention(result({ links: 1 })), true);
  assert.equal(c.copyNeedsAttention(result({ unusable: 1 })), true);
});
