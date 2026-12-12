// Extract's pure pieces: which rows offer it, the new folder's name, and the
// line that says what happened. No server, no state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const formatURL = moduleURL(read("./format.ts"));
const filesURL = moduleURL(read("./files-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const api = await import(filesURL);
const x = await import(moduleURL(read("./files-extract.ts").replaceAll('"./files-api"', JSON.stringify(filesURL))));
const routes = JSON.parse(read("./customer-routes.json"));

const when = "2026-11-24T10:00:00.5Z";
const result = (change = {}) => ({ path: "public_html/shop", new_folder: true, files: 0, folders: 0, replaced: 0, bytes: 0, links: 0, special: 0, unusable: 0, not_placed: 0, denied: 0, ...change });

test("the archive endings are the server's (sitefiles.ArchiveKind)", () => {
  const table = {
    "site.zip": "zip", "SITE.ZIP": "zip", "backup.tar": "tar", "backup.tar.gz": "tar.gz", "Backup.TGZ": "tar.gz",
    "a.b.tar.gz": "tar.gz", "notes.txt": undefined, "dump.gz": undefined, "site.rar": undefined, "zip": undefined, ".zip": "zip",
    "site.zip.txt": undefined, "site.7z": undefined,
  };
  for (const [name, want] of Object.entries(table)) assert.equal(api.archiveKind(name), want, name);
});

test("only an archive file offers Extract", () => {
  assert.equal(x.canExtract({ name: "shop.zip", type: "file" }), true);
  assert.equal(x.canExtract({ name: "shop.tgz", type: "file" }), true);
  assert.equal(x.canExtract({ name: "shop.zip", type: "folder" }), false);
  assert.equal(x.canExtract({ name: "shop.zip", type: "link" }), false);
  assert.equal(x.canExtract({ name: "shop.zip", type: "other" }), false);
  assert.equal(x.canExtract({ name: "index.php", type: "file", size: 1, mode: "0644", modified: when }), false);
});

test("the route is the one the customer table allows on a customer's own website", () => {
  assert.equal(x.extractRoute, "POST /api/v1/websites/sites/{account_id}/files/extract");
  assert.equal(routes[x.extractRoute], "ownWebsite");
});

test("a new folder is named after the archive, next to it", () => {
  assert.equal(x.archiveStem("shop.zip"), "shop");
  assert.equal(x.archiveStem("My Site.TAR.GZ"), "My Site");
  assert.equal(x.archiveStem("site.tgz"), "site");
  assert.equal(x.archiveStem("site.v2.tar"), "site.v2");
  assert.equal(x.archiveStem(".zip"), "archive");
  assert.equal(x.archiveStem("...zip"), "archive");
  assert.equal(x.newFolderName("shop.zip", new Set(["shop.zip"])), "shop");
  assert.equal(x.newFolderName("shop.zip", new Set(["shop.zip", "shop", "shop-2"])), "shop-3");
  assert.equal(x.extractTo("public_html", "new", "shop"), "public_html/shop");
  assert.equal(x.extractTo("", "new", "shop"), "shop");
  assert.equal(x.extractTo("public_html", "here", "shop"), "public_html");
  assert.equal(x.extractTo("", "here", "shop"), "");
  assert.equal(x.newFolderTaken("shop", new Set(["shop"])), "A file or folder named shop is already here. Choose another name, or extract into this folder instead.");
  assert.equal(x.newFolderTaken("shop-2", new Set(["shop"])), undefined);
});

test("the result line says what was written, where, and what was not", () => {
  assert.equal(x.extractSummary(result({ files: 214, folders: 31, links: 2 })), "Extracted 214 files and 31 folders into /public_html/shop. 2 links were not extracted.");
  assert.equal(x.extractSummary(result({ files: 1, folders: 1, links: 1 })), "Extracted 1 file and 1 folder into /public_html/shop. 1 link was not extracted.");
  assert.equal(x.extractSummary(result({ path: "", new_folder: false, files: 3 })), "Extracted 3 files into the home folder.");
  assert.equal(x.extractSummary(result({ path: "public_html", new_folder: false, files: 3, replaced: 2 })), "Extracted 3 files into /public_html. 2 of them replaced files that were already there.");
  assert.equal(x.extractSummary(result({ path: "public_html", new_folder: false, files: 1, replaced: 1 })), "Extracted 1 file into /public_html. It replaced a file that was already there.");
  assert.equal(x.extractSummary(result({ files: 0, folders: 0, links: 3 })), "Made the folder /public_html/shop, but the archive held nothing to extract into it. 3 links were not extracted.");
  assert.equal(x.extractSummary(result({ new_folder: false, path: "public_html", special: 1, unusable: 2 })),
    "Nothing was extracted into /public_html. 1 device or pipe was not extracted. 2 names the file manager cannot show were not extracted; use SFTP for them.");
  assert.equal(x.extractSummary(result({ new_folder: false, path: "public_html", files: 4, not_placed: 2 })),
    "Extracted 4 files into /public_html. 2 files or folders were not put in place because the folder changed while the archive was extracted. Reload the folder to see it as it is now.");
  // Denied are kept out by the website's own permissions, not by a change
  // of the folder: the line says so and what to do, apart from not_placed.
  // What it did put in place is there now, so extracting again needs
  // replacing on, by the dialog's own label for it.
  assert.equal(x.extractSummary(result({ new_folder: false, path: "public_html", files: 4, denied: 3 })),
    "Extracted 4 files into /public_html. 3 files or folders were not put in place because the website's own permissions no longer allow adding files to the folder they go in. Change that folder's permissions in the file manager, then extract into the same folder again with “Replace files that are already there” ticked.");
  assert.equal(x.extractSummary(result({ new_folder: false, path: "public_html", files: 4, not_placed: 1, denied: 1 })),
    "Extracted 4 files into /public_html. 1 file or folder was not put in place because the folder changed while the archive was extracted. Reload the folder to see it as it is now. 1 file or folder was not put in place because the website's own permissions no longer allow adding files to the folder it goes in. Change that folder's permissions in the file manager, then extract into the same folder again with “Replace files that are already there” ticked.");
  assert.equal(x.extractSummary(result({ files: 1214, folders: 2 }), (n) => n.toLocaleString("en")), "Extracted 1,214 files and 2 folders into /public_html/shop.");
  assert.equal(x.extractReplaceLabel, "Replace files that are already there");
});

test("the dialog says what extract never does before anything is sent", () => {
  assert.match(x.extractRules, /^Links and devices in the archive are never extracted, and an archive with a name that would land outside the folder is refused whole\./);
  assert.match(x.extractRules, /refused or fails, nothing is kept/);
  assert.equal(x.extractButton("new"), "Extract into the new folder");
  assert.equal(x.extractButton("here"), "Extract here");
});
