// A cPanel backup file for Move a website here: the answer's shape and the chosen file's checks; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const phpURL = moduleURL(readFileSync(new URL("./migration-php.ts", import.meta.url), "utf8"));
const formatURL = moduleURL(readFileSync(new URL("./format.ts", import.meta.url), "utf8"));
const archive = await import(moduleURL(readFileSync(new URL("./migration-archive.ts", import.meta.url), "utf8").replaceAll('"./migration-php"', JSON.stringify(phpURL)).replaceAll('"./format"', JSON.stringify(formatURL))));

const answer = (change = {}) => ({
  source: {
    id: "d".repeat(32), via: "archive", expires_at: "2026-11-28T10:00:00Z", host: "", port: 0, key_line: "", install_command: "", host_keys: [], pinned_fingerprint: "",
    archive: { user: "shopone", domain: "shop.example.com", databases: ["shopone_wp"], bytes: 4096, home_bytes: 2048, home: "/home/shopone",
      not_carried: [{ part: "mail", text: "Email accounts and their mail stay with the old host." }, { part: "file", text: "A link to a place outside the website's home was not copied.", where: "public_html/x" }] },
    ...change,
  },
});

test("the server's answer for an uploaded backup file is read", () => {
  const s = archive.parseArchiveSource(answer());
  assert.equal(s.archive.user, "shopone");
  assert.deepEqual(s.archive.databases, ["shopone_wp"]);
  assert.deepEqual(s.archive.not_carried[0], { part: "mail", text: "Email accounts and their mail stay with the old host.", where: "" });
  assert.equal(s.archive.not_carried[1].where, "public_html/x");
  // A server from before PHP versions sends neither the source nor the plan.
  assert.equal(s.archive.php_source, "");
  assert.equal(s.php_plan, undefined);
});

test("the file's PHP version and whether it is installed here are read", () => {
  const base = answer().source;
  const s = archive.parseArchiveSource({ source: { ...base, archive: { ...base.archive, php_source: "ea-php74" }, php: { php: "7.4", php_exact: true, php_installed: false, php_nearest: "8.3" } } });
  assert.equal(s.archive.php_source, "ea-php74");
  assert.deepEqual(s.php_plan, { php: "7.4", php_exact: true, php_installed: false, php_nearest: "8.3" });
  assert.equal(archive.parseArchiveSource({ source: { ...base, php: { php: "seven" } } }), undefined);
  assert.equal(archive.parseArchiveSource({ source: { ...base, archive: { ...base.archive, php_source: 74 } } }), undefined);
});

test("whether the site answers for its www. form is read", () => {
  const base = answer().source;
  assert.equal(archive.parseArchiveSource(answer()).archive.www, false, "a server from before www sends none");
  assert.equal(archive.parseArchiveSource({ source: { ...base, archive: { ...base.archive, www: true } } }).archive.www, true);
  assert.equal(archive.parseArchiveSource({ source: { ...base, archive: { ...base.archive, www: "yes" } } }), undefined);
});

test("which panel made the file is read, and no other is taken", () => {
  const base = answer().source;
  assert.equal(archive.parseArchiveSource(answer()).archive.panel, "cpanel");
  assert.equal(archive.parseArchiveSource({ source: { ...base, archive: { ...base.archive, panel: "directadmin" } } }).archive.panel, "directadmin");
  assert.equal(archive.parseArchiveSource({ source: { ...base, archive: { ...base.archive, panel: "hestiacp" } } }), undefined);
});

test("an answer that is not a backup file's source is refused", () => {
  assert.equal(archive.parseArchiveSource(answer({ via: "whm" })), undefined);
  assert.equal(archive.parseArchiveSource(answer({ id: "not an id" })), undefined);
  assert.equal(archive.parseArchiveSource(answer({ archive: { user: "Shop One", domain: "x", databases: [], bytes: 1, home_bytes: 1, not_carried: [] } })), undefined);
  assert.equal(archive.parseArchiveSource(answer({ archive: { user: "shopone", domain: "shop.example.com", databases: [], bytes: -1, home_bytes: 1, not_carried: [] } })), undefined);
  assert.equal(archive.parseArchiveSource(answer({ archive: { user: "shopone", domain: "shop.example.com", databases: [], bytes: 1, home_bytes: 1, not_carried: [{ part: "x" }] } })), undefined);
  assert.equal(archive.parseArchiveSource({}), undefined);
});

test("the panel that made the file is read, cPanel when the server names none", () => {
  const file = { user: "shopone", domain: "shop.example.com", databases: [], bytes: 1, home_bytes: 1, not_carried: [] };
  for (const [sent, panel] of [[undefined, "cpanel"], ["directadmin", "directadmin"], ["cyberpanel", "cyberpanel"], ["plesk", "plesk"]]) {
    assert.equal(archive.parseArchiveSource(answer({ archive: { ...file, ...(sent && { panel: sent }) } }))?.archive.panel, panel);
  }
  assert.equal(archive.parseArchiveSource(answer({ archive: { ...file, panel: "cpanel" } })), undefined);
  assert.equal(archive.parseArchiveSource(answer({ archive: { ...file, panel: "toString" } })), undefined);
});

test("a chosen file is checked before it is sent", () => {
  assert.equal(archive.checkArchiveFile({ name: "cpmove-shopone.tar.gz", size: 10 }), undefined);
  assert.equal(archive.checkArchiveFile({ name: "backup-11.26.2026_10-00-00_shopone.tar.gz", size: 10 }), undefined);
  assert.equal(archive.checkArchiveFile({ name: "shopone.TGZ", size: 10 }), undefined);
  assert.match(archive.checkArchiveFile(undefined), /Choose the backup file/);
  assert.match(archive.checkArchiveFile({ name: "site.zip", size: 10 }), /^This is not a backup file Sifruno reads\. .*cPanel.*DirectAdmin.*CyberPanel.*Plesk.*\.tar\.gz, \.tar\.zst or \.tar\.$/);
  // Plesk's is a bare TAR.
  assert.equal(archive.checkArchiveFile({ name: "backup_example.com_2612291730.tar", size: 10 }), undefined);
  // What DirectAdmin writes unless it is told otherwise.
  assert.equal(archive.checkArchiveFile({ name: "user.admin.shopone.tar.zst", size: 10 }), undefined);
  // A website's mail is read from a cPanel file only.
  assert.match(archive.checkArchiveFile({ name: "user.admin.shopone.tar.zst", size: 10 }, archive.archiveElsewhere.mail), /^This is not a cPanel backup file\. /);
  assert.match(archive.checkArchiveFile({ name: "site.zip", size: 10 }, archive.archiveElsewhere.mail), /^This is not a cPanel backup file\. .*\.tar\.gz\.$/);
  // The glossary's words, not cPanel's file prefix.
  assert.doesNotMatch(archive.checkArchiveFile({ name: "site.zip", size: 10 }), /cpmove/);
  assert.match(archive.checkArchiveFile({ name: "cpmove-shopone.tar.gz", size: 0 }), /empty/);
  assert.match(archive.checkArchiveFile({ name: "cpmove-shopone.tar.gz", size: archive.maxArchiveBytes + 1 }), /32 GB/);
});

test("sizes read as a person reads them", () => {
  // sizeText is lib/format's formatBytes now (format.test.mjs covers it).
  assert.equal(archive.sizeText(10), "10\u00a0B");
  assert.equal(archive.sizeText(5 * 1024 * 1024), "5\u00a0MB");
  assert.equal(archive.sizeText(3 * 1024 ** 3), "3\u00a0GB");
});
