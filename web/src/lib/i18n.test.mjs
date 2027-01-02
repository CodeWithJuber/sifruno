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

test("a language with more plural forms picks by the number, as Intl.PluralRules names them", () => {
  setCatalog("ar", { "1 website": "موقع واحد", "{n} websites": { zero: "لا مواقع", two: "موقعان", few: "{n} مواقع", many: "{n} موقعًا", other: "{n} موقع" } }, "rtl");
  const websites = (n) => tn(n, "1 website", "{n} websites");
  assert.deepEqual([0, 1, 2, 3, 10, 11, 99, 100, 102, 103, 111].map(websites),
    ["لا مواقع", "موقع واحد", "موقعان", "3 مواقع", "10 مواقع", "11 موقعًا", "99 موقعًا", "100 موقع", "102 موقع", "103 مواقع", "111 موقعًا"]);
  // With no number, or a form that is missing, it is "other"; with no form at all, English.
  assert.equal(t("{n} websites"), "{n} موقع");
  setCatalog("ar", { "{n} files": { other: "{n} ملف" }, "{n} folders": {} }, "rtl");
  assert.equal(t("{n} files", { n: 3 }), "3 ملف");
  assert.equal(t("{n} folders", { n: 3 }), "3 folders");
  setCatalog("en");
});

test("in a right-to-left language a name keeps its own direction, and a number needs none", () => {
  const sentences = { "{domain} is back.": "عاد {domain} إلى العمل.", "{n} more": "{n} آخرون" };
  setCatalog("ar", sentences, "rtl");
  assert.equal(t("{domain} is back.", { domain: "a.example" }), "عاد \u2068a.example\u2069 إلى العمل.");
  assert.equal(t("{domain} is back.", { domain: "" }), "عاد  إلى العمل.");
  assert.equal(t("{n} more", { n: 4 }), "4 آخرون");
  const element = { element: "bdi" };
  assert.deepEqual(tx("{domain} is back.", { domain: element }), ["عاد ", element, " إلى العمل."]);
  assert.deepEqual(tx("{domain} is back.", { domain: "a.example" }), ["عاد ", "\u2068a.example\u2069", " إلى العمل."]);
  // No marks where the page reads from left to right.
  setCatalog("hi", sentences);
  assert.equal(t("{domain} is back.", { domain: "a.example" }), "عاد a.example إلى العمل.");
  setCatalog("en");
  assert.equal(t("{domain} is back.", { domain: "a.example" }), "a.example is back.");
});

// The list of languages with the page, the store and the catalogs stood in for.
async function pageWith(stored, { fails = false } = {}) {
  const source = stripTypeScriptTypes(readFileSync(new URL("./languages.ts", import.meta.url), "utf8"))
    .replace(/import \{ setCatalog \} from "@\/lib\/i18n";/, "const setCatalog = (...given) => globalThis.page.set.push(given);")
    .replace(/import\("\.\.\/locales\/([\w-]+)\.json"\)/g, fails ? "Promise.reject(new Error('offline'))" : '(globalThis.page.html.seen.push(globalThis.page.html.dir), Promise.resolve({ default: { from: "$1" } }))');
  const page = { html: { lang: "en", dir: "ltr", seen: [] }, set: [], kept: stored };
  globalThis.page = page;
  globalThis.document = { documentElement: page.html };
  globalThis.localStorage = { getItem: () => page.kept ?? null, setItem: (_, value) => { page.kept = value; } };
  return { page, ...await import(`data:text/javascript,${encodeURIComponent(`${source}\n// ${Math.random()}`)}`) };
}

test("Arabic turns the page round, is kept, and another language turns it back", async () => {
  const { page, languages, chooseLanguage, storedLanguage } = await pageWith();
  assert.deepEqual(languages.filter((l) => l.dir === "rtl").map((l) => [l.code, l.name]), [["ar", "العربية"]]);
  await chooseLanguage("ar");
  assert.deepEqual([page.html.lang, page.html.dir, page.kept, storedLanguage()], ["ar", "rtl", "ar", "ar"]);
  assert.deepEqual(page.set.at(-1), ["ar", { from: "ar" }, "rtl"]);
  // Figures are in Latin digits with 24 hours, and a date is set apart.
  const day = new Intl.DateTimeFormat(globalThis.panelLocale, { dateStyle: "medium", timeStyle: "short", timeZone: "UTC" }).format(new Date("2027-03-01T20:05:00Z"));
  assert.match(day, /01.*03.*2027.*20:05/);
  assert.equal(new Intl.NumberFormat(globalThis.panelLocale).format(1234.5), "1,234.5");
  assert.equal(globalThis.panelDate("x"), "\u2068x\u2069");
  await chooseLanguage("hi");
  assert.deepEqual([page.html.lang, page.html.dir, page.kept, globalThis.panelLocale, globalThis.panelDate], ["hi", "ltr", "hi", undefined, undefined]);
});

test("a catalog that cannot be read leaves the page as it was", async () => {
  const { page, chooseLanguage } = await pageWith(undefined, { fails: true });
  await assert.rejects(chooseLanguage("ar"));
  assert.deepEqual([page.html.lang, page.html.dir, page.kept, page.set.length], ["en", "ltr", undefined, 0]);
});

test("a change of language is told to whoever listens, until it stops", () => {
  let told = 0;
  const stop = subscribe(() => { told += 1; });
  setCatalog("hi", {});
  stop();
  setCatalog("en");
  assert.equal(told, 1);
});

test("search words exist in Roman Urdu, Hindi and Arabic for an email and a backup", () => {
  assert.match(synonymsOf("page-email"), /email banao.*ईमेल बनाओ.*بريد/);
  assert.match(synonymsOf("backups"), /backup wapas/);
  assert.equal(synonymsOf("constructor"), "");
});
