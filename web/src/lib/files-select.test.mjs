// Several entries at once on a website's Files page, and what the login may do: pure checks, no browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const formatURL = moduleURL(read("./format.ts"));
const filesURL = moduleURL(read("./files-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const hostURL = moduleURL(read("./your-host.ts"));
const select = await import(moduleURL(read("./files-select.ts").replaceAll('"./files-api"', JSON.stringify(filesURL)).replaceAll('"./your-host"', JSON.stringify(hostURL))));
const table = JSON.parse(read("./customer-routes.json"));

test("every route the page gates is one the server's customer table names", () => {
  for (const route of Object.values(select.fileRoutes)) assert.ok(route in table, route);
});

test("rights follow viewer.can, route by route", () => {
  const all = select.fileRights(() => true);
  assert.ok(Object.values(all).every(Boolean));
  const noDelete = select.fileRights((route) => route !== select.fileRoutes.remove);
  assert.equal(noDelete.remove, false);
  assert.equal(noDelete.rename, true);
  const asked = [];
  select.fileRights((route) => { asked.push(route); return false; });
  assert.deepEqual(asked.sort(), Object.values(select.fileRoutes).sort());
});

test("the limits line says what the login cannot do, and who can change that", () => {
  const can = (missing) => select.fileRights((route) => !missing.some((key) => select.fileRoutes[key] === route));
  assert.equal(select.rightsNote(can([])), undefined);
  // The SFTP key route alone is not a file change.
  assert.equal(select.rightsNote(can(["sftpKeys"])), undefined);
  assert.equal(select.rightsNote(can(["remove"])), "Your login cannot delete here. Only your host can change what your login may do.");
  // With the host's name set, the line names it.
  assert.equal(select.rightsNote(can(["remove"]), "HostLelo"), "Your login cannot delete here. Only HostLelo (your host) can change what your login may do.");
  assert.equal(select.rightsNote(can([]), "HostLelo"), undefined);
  assert.equal(select.rightsNote(can(["remove", "permissions"])), "Your login cannot delete or change permissions here. Only your host can change what your login may do.");
  assert.equal(select.rightsNote(can(["upload", "remove", "permissions"])), "Your login cannot upload files, delete or change permissions here. Only your host can change what your login may do.");
  const readOnly = ["upload", "newFolder", "save", "rename", "remove", "permissions", "compress", "copy"];
  assert.equal(select.rightsNote(can(readOnly)), "Your login can open and download these files, but not change them. Only your host can change what your login may do.");
  assert.equal(select.rightsNote(can([...readOnly, "download"])), "Your login can open these files, but not change them. Only your host can change what your login may do.");
  // Never sends a customer to a screen it cannot open.
  assert.doesNotMatch(select.rightsNote(can(readOnly)), /Settings|Customers|Server|Security/);
});

test("a login with only Compress can tick unlocked files and folders", () => {
  const route = "POST /api/v1/websites/sites/{account_id}/files/compress";
  assert.equal(select.fileRoutes.compress, route);
  assert.equal(table[route], "ownWebsite");
  const limited = select.fileRights((name) => name === route);
  assert.equal(limited.compress, true);
  assert.doesNotMatch(select.rightsNote(limited), /not change them|compress/);
  assert.match(select.rightsNote(select.fileRights((name) => name !== route)), /cannot compress/);
  const free = { move: true, remove: true };
  for (const type of ["file", "folder"]) assert.equal(select.selectable(free, limited, type), true);
  assert.equal(select.selectable(free, limited, "link"), false);
  assert.equal(select.selectable({ move: false, remove: false }, limited, "folder"), false);
});

test("a login with only Copy can tick unlocked files and folders", () => {
  const route = "POST /api/v1/websites/sites/{account_id}/files/copy";
  assert.equal(select.fileRoutes.copy, route);
  assert.equal(table[route], "ownWebsite");
  const limited = select.fileRights((name) => name === route);
  assert.equal(limited.copy, true);
  assert.doesNotMatch(select.rightsNote(limited), /not change them|copy/);
  assert.match(select.rightsNote(select.fileRights((name) => name !== route)), /cannot copy files/);
  const free = { move: true, remove: true };
  for (const type of ["file", "folder"]) assert.equal(select.selectable(free, limited, type), true);
  assert.equal(select.selectable(free, limited, "link"), false);
  assert.equal(select.selectable({ move: false, remove: false }, limited, "folder"), false);
});

test("a tick box only where the entry can be moved or deleted and the login may", () => {
  const free = { move: true, remove: true };
  const locked = { move: false, remove: false };
  assert.equal(select.selectable(free, { rename: true, remove: true }), true);
  assert.equal(select.selectable(free, { rename: false, remove: true }), true);
  assert.equal(select.selectable(free, { rename: true, remove: false }), true);
  assert.equal(select.selectable(free, { rename: false, remove: false }), false);
  assert.equal(select.selectable(locked, { rename: true, remove: true }), false);
});

test("the selection keeps only names the list shows, and the same set when nothing changed", () => {
  const selected = new Set(["a", "b", "c"]);
  assert.equal(select.pruneSelection(selected, ["a", "b", "c", "d"]), selected);
  assert.deepEqual([...select.pruneSelection(selected, ["a", "c"])], ["a", "c"]);
  assert.equal(select.pruneSelection(selected, []).size, 0);
  const none = new Set();
  assert.equal(select.pruneSelection(none, ["a"]), none);
});

test("all shown ticks what the list shows, and clears when all are ticked", () => {
  assert.deepEqual([...select.toggleAllShown(["a", "b"], new Set())], ["a", "b"]);
  assert.deepEqual([...select.toggleAllShown(["a", "b"], new Set(["a"]))], ["a", "b"]);
  assert.equal(select.toggleAllShown(["a", "b"], new Set(["a", "b"])).size, 0);
  assert.equal(select.toggleAllShown([], new Set()).size, 0);
  assert.equal(select.allShownState(3, 0), false);
  assert.equal(select.allShownState(3, 1), "some");
  assert.equal(select.allShownState(3, 3), true);
  assert.equal(select.allShownState(0, 0), false);
});

test("all shown answers at once on a folder of 5000 names", () => {
  const names = Array.from({ length: 5000 }, (_, i) => `cache-${i}.php`);
  const started = performance.now();
  const all = select.toggleAllShown(names, new Set());
  const kept = select.pruneSelection(all, names.slice(0, 2500));
  const took = performance.now() - started;
  assert.equal(all.size, 5000);
  assert.equal(kept.size, 2500);
  assert.ok(took < 200, `${took} ms`);
});

test("the bar's words", () => {
  const thousands = (n) => n.toLocaleString("en-US");
  assert.equal(select.selectAllLabel(340, false, thousands), "Select all 340");
  assert.equal(select.selectAllLabel(3000, false, thousands), "Select all 3,000");
  assert.equal(select.selectAllLabel(1, false), "Select the 1 entry");
  assert.equal(select.selectAllLabel(12, true), "Select the 12 that match");
  assert.equal(select.selectAllLabel(1, true), "Select the 1 that matches");
  assert.equal(select.selectedText(3), "3 selected");
  assert.equal(select.selectionAnnouncement(0), "Nothing selected.");
  assert.equal(select.selectionAnnouncement(1200, thousands), "1,200 selected.");
});

test("moving several: refused before sending, by name, where the panel can tell", () => {
  assert.deepEqual(select.checkMoveMany("public_html", ["a.php", "b.php"], "public_html"), { blocked: { why: "They are already in /public_html.", next: "Choose another folder." }, refusals: [] });
  assert.equal(select.checkMoveMany("public_html", ["a.php"], "public_html").blocked.why, "It is already in /public_html.");
  assert.match(select.checkMoveMany("public_html", ["a.php"], ".lsns/tmp").blocked.why, /^\/\.lsns\/tmp is locked/);
  assert.match(select.checkMoveMany("", ["notes.txt"], "x", undefined, "Kept by the platform.").blocked.why, /locked: Kept by the platform\./);
  assert.ok(select.checkMoveMany("public_html", [], "x").blocked);
  // The destination is one of the selected folders, or inside one.
  const self = select.checkMoveMany("public_html", ["images", "wp-content", "index.php"], "public_html/images");
  assert.equal(self.blocked, undefined);
  assert.deepEqual(self.refusals.map((r) => r.name), ["images"]);
  assert.match(self.refusals[0].why, /inside images itself/);
  const inside = select.checkMoveMany("public_html", ["images", "wp-content"], "public_html/wp-content/uploads");
  assert.deepEqual(inside.refusals.map((r) => r.name), ["wp-content"]);
  // A name already there.
  const taken = select.checkMoveMany("public_html", ["readme.html", "index.php"], "public_html/images", new Set(["readme.html", "logo.png"]));
  assert.deepEqual(taken.refusals, [{ name: "readme.html", why: "/public_html/images already has a file or folder named readme.html, and a move never replaces one." }]);
  // Fine.
  assert.deepEqual(select.checkMoveMany("public_html", ["index.php", "photo.jpg"], "backups", new Set(["old.zip"])), { refusals: [] });
  assert.equal(select.moveManySummary(3, "public_html/images"), "Move 3 entries to /public_html/images.");
  assert.equal(select.moveManySummary(1, ""), "Move 1 entry to the home folder.");
});

test("what moving several changes", () => {
  assert.deepEqual(select.moveManyEffects("public_html", "public_html/images", 3), ["Links to them by their old addresses, in pages or code, stop working."]);
  assert.deepEqual(select.moveManyEffects("public_html", "backups", 2), ["Links to them by their old addresses, in pages or code, stop working.", "They leave public_html, so the website no longer serves them."]);
  assert.deepEqual(select.moveManyEffects("backups", "public_html", 1), ["Links to it by its old address, in pages or code, stop working.", "It goes into public_html, so anyone may be able to open it at the website's address."]);
  assert.deepEqual(select.moveManyEffects("", "backups", 2), ["Links to them by their old addresses, in pages or code, stop working."]);
});

test("the delete question counts files and folders and names the first few", () => {
  const entries = [
    { name: "a.php", type: "file" }, { name: "b.php", type: "file" }, { name: "old", type: "folder" },
    { name: "c.php", type: "file" }, { name: "d.php", type: "file" }, { name: "e.php", type: "file" }, { name: "f.php", type: "file" },
  ];
  const q = select.deleteQuestion(entries);
  assert.equal(q.title, "Delete 6 files and 1 folder?");
  assert.deepEqual(q.names, ["a.php", "b.php", "old", "c.php", "d.php"]);
  assert.equal(q.more, 2);
  assert.equal(select.moreText(q.more), "and 2 more");
  assert.equal(q.body, "Everything inside the folder goes too. They move to the trash, where you can put them back for 30 days. The trash counts against the website's disk quota: if you need the space now, choose Delete for good, which cannot be undone here.");
  assert.equal(select.deleteQuestion(entries, 5, String, false).body, "Everything inside the folder is deleted too. This cannot be undone here; a backup can bring them back.");
  assert.equal(select.deleteQuestion([{ name: "x", type: "file" }]).title, "Delete 1 file?");
  assert.equal(select.deleteQuestion([{ name: "x", type: "file" }]).body, "It moves to the trash, where you can put it back for 30 days. The trash counts against the website's disk quota: if you need the space now, choose Delete for good, which cannot be undone here.");
  assert.equal(select.deleteQuestion([{ name: "x", type: "link" }, { name: "y", type: "folder" }, { name: "z", type: "folder" }]).title, "Delete 2 folders and 1 link?");
  assert.equal(select.countWords([{ name: "s", type: "other" }, { name: "f", type: "folder" }, { name: "l", type: "link" }]), "1 file, 1 folder and 1 link");
  assert.equal(select.deleteQuestion([{ name: "x", type: "file" }]).more, 0);
});

test("a long hostile name is only shown, never matched or parsed", () => {
  const name = `${"*".repeat(200)}?.php`;
  const started = performance.now();
  const q = select.deleteQuestion([{ name, type: "file" }]);
  const m = select.checkMoveMany("public_html", [name], "public_html/images", new Set([name]));
  assert.ok(performance.now() - started < 100);
  assert.deepEqual(q.names, [name]);
  assert.equal(m.refusals[0].name, name);
});

test("progress and when a failure stops the rest", () => {
  assert.equal(select.progressLine("move", 2, 12), "Moving 3 of 12");
  assert.equal(select.progressLine("delete", 0, 1), "Deleting 1 of 1");
  assert.equal(select.stopsTheRun({ status: 409, technical: "POST x returned HTTP 409" }), false);
  assert.equal(select.stopsTheRun({ status: 403, technical: "POST x returned HTTP 403" }), false);
  assert.equal(select.stopsTheRun({ status: 0, technical: "move refused by the panel's own check; nothing was sent" }), false);
  assert.equal(select.stopsTheRun({ status: 0, technical: "POST x: network error" }), true);
  assert.equal(select.stopsTheRun({ status: 0, technical: "POST x: no answer in time" }), true);
  assert.equal(select.stopsTheRun({ status: 401, technical: "" }), true);
  assert.equal(select.stopsTheRun({ status: 503, technical: "" }), true);
  assert.equal(select.haltReason({ status: 0 }), "the panel lost its connection to the server");
  assert.equal(select.haltReason({ status: 401 }), "your sign-in ended");
});

test("the report's first line", () => {
  const base = { kind: "move", total: 3, done: 3, failed: 0, notTried: 0, stopped: false, to: "public_html/images" };
  assert.equal(select.runSummary(base), "Moved all 3 to /public_html/images.");
  assert.equal(select.runSummary({ ...base, total: 1, done: 1 }), "Moved 1 entry to /public_html/images.");
  assert.equal(select.runSummary({ ...base, done: 2, failed: 1 }), "Moved 2 of 3 to /public_html/images. 1 could not be moved; it is listed below with why.");
  assert.equal(select.runSummary({ ...base, done: 1, notTried: 2, stopped: true }), "Moved 1 of 3 to /public_html/images. 2 were not tried because you pressed Stop.");
  assert.equal(select.runSummary({ ...base, done: 1, failed: 1, notTried: 1, halted: "the panel lost its connection to the server" }),
    "Moved 1 of 3 to /public_html/images. 1 could not be moved; it is listed below with why. 1 was not tried because the panel lost its connection to the server.");
  assert.equal(select.runSummary({ kind: "delete", total: 12, done: 12, failed: 0, notTried: 0, stopped: false }), "Deleted all 12.");
  assert.equal(select.runSummary({ kind: "delete", total: 12, done: 10, failed: 2, notTried: 0, stopped: false }), "Deleted 10 of 12. 2 could not be deleted; each is listed below with why.");
  assert.equal(select.runSummary({ ...base, to: "" }), "Moved all 3 to the home folder.");
  // A run into the trash says so; it names no folder.
  assert.equal(select.runSummary({ kind: "trash", total: 2, done: 2, failed: 0, notTried: 0, stopped: false }), "Moved all 2 to the trash.");
  assert.equal(select.runSummary({ kind: "trash", total: 2, done: 1, failed: 1, notTried: 0, stopped: false }), "Moved 1 of 2 to the trash. 1 could not be moved to the trash; it is listed below with why.");
  assert.equal(select.progressLine("trash", 0, 2), "Moving to the trash 1 of 2");
  assert.deepEqual(select.selectAgain([{ name: "a", ok: true }, { name: "b", ok: false }], ["c", "d"]), ["b", "c", "d"]);
});

test("the search in the address", () => {
  assert.equal(select.findFromAddress({ path: "public_html", find: "*.php" }), "*.php");
  assert.equal(select.findFromAddress({ find: 12 }), "12");
  assert.equal(select.findFromAddress({ find: true }), "");
  assert.equal(select.findFromAddress({ find: ["a"] }), "");
  assert.equal(select.findFromAddress({}), "");
  assert.equal(select.findFromAddress(undefined), "");
  assert.equal(select.findFromAddress({ find: "x".repeat(5000) }).length, 1024);
  assert.deepEqual(select.filesSearch("public_html", "*.php"), { path: "public_html", find: "*.php" });
  assert.deepEqual(select.filesSearch("", "wp"), { find: "wp" });
  assert.deepEqual(select.filesSearch("public_html", "  "), { path: "public_html" });
  assert.deepEqual(select.filesSearch("", ""), {});
});
