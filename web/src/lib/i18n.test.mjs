import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";

const load = async (path) => import(`data:text/javascript,${encodeURIComponent(stripTypeScriptTypes(readFileSync(new URL(path, import.meta.url), "utf8")))}`);
const { t, tn, tx, setCatalog, currentLanguage, subscribe } = await load("./i18n.ts");
const { synonymsOf } = await load("../shell/synonyms.ts");

test("English is the sentence itself, with its placeholders filled", () => {
  setCatalog("en");
  assert.equal(t("Make several"), "Make several");
  assert.equal(t("Made {n} mailboxes.", { n: 3 }), "Made 3 mailboxes.");
});

test("a translation is used, and a missing or empty one falls back to English", () => {
  setCatalog("ur-Latn", { "New website": "Nayi website", "Made {n} mailboxes.": "{n} mailboxes ban gaye.", Clear: "" });
  assert.equal(currentLanguage(), "ur-Latn");
  assert.equal(t("New website"), "Nayi website");
  assert.equal(t("Made {n} mailboxes.", { n: 2 }), "2 mailboxes ban gaye.");
  assert.equal(t("Clear"), "Clear");
  assert.equal(t("Not in the catalog"), "Not in the catalog");
  // A key that an object has of its own accord is no translation.
  assert.equal(t("constructor"), "constructor");
  setCatalog("en");
});

test("a placeholder with no value stays, and a value is text, not a pattern", () => {
  assert.equal(t("{domain} is {state}", { domain: "a.example" }), "a.example is {state}");
  assert.equal(t("Hello {name}", { name: "$& {name}" }), "Hello $& {name}");
});

test("tn picks one or many", () => {
  setCatalog("hi", { "1 mailbox": "1 मेलबॉक्स", "{n} mailboxes": "{n} मेलबॉक्स" });
  assert.equal(tn(1, "1 mailbox", "{n} mailboxes"), "1 मेलबॉक्स");
  assert.equal(tn(0, "1 mailbox", "{n} mailboxes"), "0 मेलबॉक्स");
  setCatalog("en");
  assert.equal(tn(2, "1 mailbox", "{n} mailboxes"), "2 mailboxes");
});

test("tx puts parts that are not text where the translation has them", () => {
  const name = { element: "bdi" };
  assert.deepEqual(tx("Notice from {host}", { host: name }), ["Notice from ", name]);
  setCatalog("ur-Latn", { "Notice from {host}": "{host} ki taraf se" });
  assert.deepEqual(tx("Notice from {host}", { host: name }), [name, " ki taraf se"]);
  setCatalog("en");
});

test("a change of language is told to whoever listens, until it stops", () => {
  let told = 0;
  const stop = subscribe(() => { told += 1; });
  setCatalog("hi", {});
  stop();
  setCatalog("en");
  assert.equal(told, 1);
});

test("search words exist in Roman Urdu and Hindi for an email and a backup", () => {
  assert.match(synonymsOf("page-email"), /email banao.*ईमेल बनाओ/);
  assert.match(synonymsOf("backups"), /backup wapas/);
  assert.equal(synonymsOf("constructor"), "");
});
