// "Find in this folder": which names match what was typed, and what the page says.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const find = await import(moduleURL(readFileSync(new URL("./files-find.ts", import.meta.url), "utf8")));

const names = ["index.php", "index.php.bak", "README.md", "wp-config.php", "café.txt", "Ångström.jpg", "a+b(1).txt", "notes [old].txt", "x.PHP"];
const entries = names.map((name) => ({ name }));
const found = (query) => find.filterEntries(entries, query).map((e) => e.name);

test("plain text matches anywhere, ignoring case and accents", () => {
  assert.deepEqual(found("config"), ["wp-config.php"]);
  assert.deepEqual(found("readme"), ["README.md"]);
  assert.deepEqual(found("CAFE"), ["café.txt"]);
  assert.deepEqual(found("angstrom"), ["Ångström.jpg"]);
  assert.deepEqual(found("café"), ["café.txt"]);
  // Regular-expression characters are plain text.
  assert.deepEqual(found("a+b(1)"), ["a+b(1).txt"]);
  assert.deepEqual(found("[old]"), ["notes [old].txt"]);
  assert.deepEqual(found("."), names);
});

test("nothing typed, or only spaces, keeps every name in its order", () => {
  assert.deepEqual(found(""), names);
  assert.deepEqual(found("   "), names);
  assert.equal(find.nameMatcher(" "), undefined);
  assert.equal(find.findActive(" "), false);
  assert.equal(find.findActive(" a "), true);
  assert.deepEqual(found("  config "), ["wp-config.php"]);
});

test("* and ? match the whole name", () => {
  assert.deepEqual(found("*.php"), ["index.php", "wp-config.php", "x.PHP"]);
  assert.deepEqual(found("index.*"), ["index.php", "index.php.bak"]);
  assert.deepEqual(found("?.php"), ["x.PHP"]);
  assert.deepEqual(found("*[old]*"), ["notes [old].txt"]);
  assert.deepEqual(found("a+b(?).txt"), ["a+b(1).txt"]);
  assert.deepEqual(found("*"), names);
  assert.deepEqual(found("*.zip"), []);
});

test("the count and what a screen reader hears", () => {
  assert.equal(find.findCountText(12, 340), "12 of 340 match");
  assert.equal(find.findCountText(1, 340), "1 of 340 matches");
  assert.equal(find.findCountText(1200, 3400, (n) => n.toLocaleString("en-US")), "1,200 of 3,400 match");
  assert.equal(find.findAnnouncement("wp", 12, 340), "12 of 340 match wp.");
  assert.equal(find.findAnnouncement(" zz ", 0, 340), "Nothing in this folder matches zz.");
  assert.equal(find.findAnnouncement("", 340, 340), "Showing all 340 entries in this folder.");
  assert.equal(find.findAnnouncement("", 1, 1), "Showing all 1 entry in this folder.");
});

test("the hint says it searches this folder only, and only the names listed", () => {
  assert.match(find.findHint("/public_html", false), /^Searches the names in \/public_html only, not inside its folders\./);
  assert.doesNotMatch(find.findHint("/public_html", false), /listed here/);
  assert.match(find.findHint("the home folder", true), /Only the names listed here are searched\.$/);
});

test("a big folder filters quickly", () => {
  const many = Array.from({ length: 5000 }, (_, i) => ({ name: `file-${i}.php` }));
  const started = performance.now();
  assert.equal(find.filterEntries(many, "*9.php").length, 500);
  assert.ok(performance.now() - started < 200);
});

test("a pattern with several * stays quick on a long name", () => {
  // Built as a regular expression (".*" for each *), this took 19 seconds
  // for one name with four *, and did not end with five.
  const name = "a".repeat(255);
  for (const stars of [4, 8, 16]) {
    const started = performance.now();
    assert.equal(find.nameMatcher(`${"*a".repeat(stars)}*b`)(name), false);
    assert.equal(find.nameMatcher(`${"*a".repeat(stars)}*`)(name), true);
    assert.ok(performance.now() - started < 200, `${stars} stars`);
  }
  const many = Array.from({ length: 5000 }, () => ({ name }));
  const started = performance.now();
  assert.equal(find.filterEntries(many, "*a*a*a*a*a*b").length, 0);
  assert.ok(performance.now() - started < 2000);
});

test("* and ? by character: edges", () => {
  const match = (pattern, name) => find.nameMatcher(pattern)(name);
  assert.equal(match("*", ""), true);
  assert.equal(match("?", ""), false);
  assert.equal(match("a*", "a"), true);
  assert.equal(match("a*b", "ab"), true);
  assert.equal(match("a*b", "aXXb"), true);
  assert.equal(match("a*b", "aXXbc"), false);
  assert.equal(match("a**b", "ab"), true);
  assert.equal(match("*a*b*", "xxaxxbxx"), true);
  assert.equal(match("*ab", "aab"), true);
  assert.equal(match("*aab", "aaab"), true);
  assert.equal(match("a?c", "abc"), true);
  assert.equal(match("a?c", "ac"), false);
  // One ? is one character, also outside the basic plane.
  assert.equal(match("?.png", "\u{1F600}.png"), true);
  assert.equal(match("??.png", "\u{1F600}.png"), false);
  // Regular-expression characters in a pattern are plain text.
  assert.equal(match("*.t+t", "a.t+t"), true);
  assert.equal(match("*.t+t", "a.ttt"), false);
  assert.equal(match("(*)", "(1)"), true);
});
