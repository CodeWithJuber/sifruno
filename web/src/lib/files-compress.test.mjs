// Compress's pure pieces: which rows offer it, the .zip's name, what the
// dialog says, and the line that says what happened. No server, no state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const formatURL = moduleURL(read("./format.ts"));
const filesURL = moduleURL(read("./files-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const c = await import(moduleURL(read("./files-compress.ts").replaceAll('"./files-api"', JSON.stringify(filesURL)).replaceAll('"./format"', JSON.stringify(formatURL))));

const when = "2026-11-24T10:00:00.5Z";
const entry = (name, type = "file", change = {}) => ({ name, type, size: type === "file" ? 10 : 0, mode: "0644", modified: when, ...change });
const result = (change = {}) => ({ path: "public_html/site.zip", files: 214, folders: 31, bytes: 40 << 20, size: 13002342, links: 2, special: 0, locked: 0, unusable: 0, ...change });
const plain = (s) => s.replaceAll(" ", " ");

test("a folder offers Compress, except OpenLiteSpeed's", () => {
  assert.equal(c.canCompress(entry("site", "folder"), "public_html/site"), true);
  assert.equal(c.canCompress(entry("public_html", "folder", { locked: "The folder the website serves." }), "public_html"), true);
  assert.equal(c.canCompress(entry(".lsns", "folder", { locked: "OpenLiteSpeed's" }), ".lsns"), false);
  assert.equal(c.canCompress(entry("tmp", "folder"), ".lsns/tmp"), false);
  assert.equal(c.canCompress(entry("index.php"), "public_html/index.php"), false);
  assert.equal(c.canCompress(entry("to-site", "link"), "to-site"), false);
  assert.equal(c.canCompress(entry("fifo", "other"), "fifo"), false);
});

test("the .zip is named after what it holds, with a free name", () => {
  assert.equal(c.zipName("site", new Set(["site"])), "site.zip");
  assert.equal(c.zipName("site", new Set(["site", "site.zip"])), "site-2.zip");
  assert.equal(c.zipName("site", new Set(["site.zip", "site-2.zip", "SITE-3.zip"])), "site-3.zip");
  assert.equal(c.zipName("x".repeat(255), new Set()), "archive.zip");
  assert.equal(c.zipName("", new Set(["archive.zip"])), "archive-2.zip");
  // One ticked name is named after it; several after the folder they are in.
  assert.equal(c.zipStem(["index.php"], "public_html/blog"), "index.php");
  assert.equal(c.zipStem(["a", "b"], "public_html/blog"), "blog");
  assert.equal(c.zipStem(["a", "b"], ""), "files");
});

test("a typed .zip name is checked against the folder before sending", () => {
  assert.equal(c.zipNameProblem("site.zip", new Set()), undefined);
  assert.equal(c.zipNameProblem("Site.ZIP", new Set()), undefined);
  assert.equal(c.zipNameProblem("", new Set()), "Enter a name.");
  assert.equal(c.zipNameProblem("site.tar.gz", new Set()), "The name must end in .zip: a compress makes a .zip archive.");
  assert.equal(c.zipNameProblem("a/b.zip", new Set()), "A name cannot hold a slash (/). Open the folder first, then make the new one there.");
  assert.equal(c.zipNameProblem("site.zip", new Set(["site.zip"])), "A file or folder named site.zip is already here, and a compress never replaces one. Choose another name.");
  assert.equal(c.zipTo("public_html", "site.zip"), "public_html/site.zip");
  assert.equal(c.zipTo("", "site.zip"), "site.zip");
});

test("the dialog says what goes into the .zip and what does not", () => {
  assert.equal(c.compressWhat({ folder: "public_html", entry: entry("site", "folder") }), "Everything in site goes into the .zip, at its top. The .zip is made beside it, in /public_html.");
  assert.equal(c.compressWhat({ folder: "", entries: [entry("index.php")] }), "index.php goes into the .zip, which is made beside it, in the home folder.");
  assert.equal(c.compressWhat({ folder: "public_html", entries: [entry("a"), entry("b", "folder"), entry("c")] }), "The 3 ticked files and folders go into the .zip, which is made beside them, in /public_html.");
  assert.deepEqual(c.tickedList([entry("a"), entry("b"), entry("c"), entry("d"), entry("e"), entry("f"), entry("g")], 5, String), { shown: ["a", "b", "c", "d", "e"], more: "and 2 more" });
  assert.match(c.compressRules, /Links, devices, pipes and sockets are left out/);
  assert.match(c.compressRules, /never followed/);
  assert.match(c.compressRules, /0600/);
  assert.match(c.compressRules, /no \.zip is made/);
  assert.match(c.extractWarning, /empty.*1 GiB.*16 MiB.*200.*SFTP/);
  assert.equal(c.compressButton, "Compress");
});

test("empty, skipped or externally extractable archives need attention", () => {
  const complete = result({ links: 0 });
  assert.equal(c.compressNeedsAttention(complete), false);
  for (const reason of ["links", "special", "locked", "unusable"]) {
    assert.equal(c.compressNeedsAttention({ ...complete, [reason]: 1 }), true);
  }
  assert.equal(c.compressNeedsAttention(result({files: 0, folders: 0, bytes: 0, links: 0, size: 22})), true);
  for (const [bytes, size, expected] of [[16<<20, 100, false], [(16<<20)+1, 100, true], [20000000, 100000, false], [20000001, 100000, true], [1<<30, 9000000, false], [(1<<30)+1, 9000000, true]]) {
    const archive = { ...complete, files: 1, bytes, size };
    assert.equal(c.compressNeedsAttention(archive), expected);
    assert.equal(c.compressSummary(archive).includes("SFTP"), expected);
  }
});

test("too many ticked names are said before anything is sent", () => {
  const names = (n, size = 1) => Array.from({ length: n }, (_, i) => entry(`${"x".repeat(size)}${i}`));
  assert.equal(c.tickedProblem(names(1000), String), undefined);
  assert.equal(c.tickedProblem(names(1001), String), "1001 are ticked, more than the 1000 one compress takes. Compress the folder that holds them instead, from its menu, or tick fewer.");
  assert.match(c.tickedProblem(names(200, 200), String), /names are too long together/);
});

test("the result line says what was made, from what, and what was left out", () => {
  assert.equal(plain(c.compressSummary(result())), "Made site.zip (12 MiB) from 214 files and 31 folders. 2 links were left out.");
  assert.equal(plain(c.compressSummary(result({ files: 1, folders: 0, links: 0, size: 2048, bytes: 4096 }))), "Made site.zip (2 KiB) from 1 file.");
  assert.equal(plain(c.compressSummary(result({ files: 0, folders: 1, links: 1, size: 120, bytes: 0 }))), "Made site.zip (120 B) from 1 folder. 1 link was left out.");
  assert.equal(plain(c.compressSummary(result({ files: 0, folders: 0, links: 0, size: 22, bytes: 0 }))), "Made site.zip (22 B), but there was nothing in it to compress.");
  assert.equal(plain(c.compressSummary(result({ links: 0, special: 3, locked: 1, unusable: 2, path: "files.zip" }))),
    "Made files.zip (12 MiB) from 214 files and 31 folders. 3 devices, pipes or sockets were left out. .lsns was left out: it is locked. 2 names the file manager cannot show were left out; use SFTP for them.");
  assert.equal(plain(c.compressSummary(result({ special: 1, links: 0, unusable: 1 }))),
    "Made site.zip (12 MiB) from 214 files and 31 folders. 1 device, pipe or socket was left out. 1 name the file manager cannot show was left out; use SFTP for it.");
  assert.equal(plain(c.compressSummary(result({ files: 1234 }), (n) => n.toLocaleString("en-US"))), "Made site.zip (12 MiB) from 1,234 files and 31 folders. 2 links were left out.");
});
