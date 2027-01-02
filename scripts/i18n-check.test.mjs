import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { checkCatalog, sentencesIn } from "./i18n-check.mjs";

test("finds the sentences of t, tn, tx, msg and a handed say", () => {
  const source = [
    'import type { Say } from "@/lib/i18n";',
    '// t("an example in a comment")',
    't("New website"); t(\'It is "here"\'); msg("Kept as data"); tx("Notice from {host}", { host });',
    'tn(sites.length, "1 website", "{n} websites"); say("Handed on", { n });',
    't(label); t(`Template ${x}`); format("not this"); shell.t("nor this");',
  ].join("\n");
  assert.deepEqual(sentencesIn(source).sort(), ["1 website", "It is \"here\"", "Handed on", "Kept as data", "New website", "Notice from {host}", "{n} websites"].sort());
});

test("say in a file without the translator is another function", () => {
  assert.deepEqual(sentencesIn('const say = (text) => text; say("A mail sentence");'), []);
});

test("reports what is missing, unused and broken", () => {
  const report = checkCatalog(["Open {page}", "Clear", "1 website"], { "Open {page}": "{seite} kholo", "1 website": "ek website", Gone: "gaya" });
  assert.deepEqual(report.missing, ["Clear"]);
  assert.deepEqual(report.unused, ["Gone"]);
  assert.equal(report.broken.length, 1);
  assert.equal(checkCatalog(["{n} websites"], { "{n} websites": "kai websites" }).broken.length, 0);
  assert.equal(checkCatalog(["Clear"], { Clear: " " }).broken.length, 1);
});

test("plural forms need each form of the language but zero and one, and the sentence a number", () => {
  const arabic = (value, key = "{n} websites") => checkCatalog([key], { [key]: value }, { language: "ar", rightToLeft: true }).broken;
  const forms = { two: "موقعان", few: "{n} مواقع", many: "{n} موقعًا", other: "{n} موقع" };
  assert.deepEqual(arabic(forms), []);
  assert.match(arabic({ two: "موقعان", other: "{n} موقع" })[0], /plural forms missing: few, many/);
  assert.match(arabic({ ...forms, several: "مواقع" })[0], /not a plural form of ar: several/);
  assert.match(arabic({ ...forms, few: "" })[0], /empty translation/);
  assert.match(arabic({ ...forms, few: "{count} مواقع" })[0], /placeholders differ/);
  assert.match(arabic(forms, "Websites")[0], /without \{n\}/);
  assert.match(arabic(null)[0], /empty translation/);
  // English and Hindi count in two.
  assert.deepEqual(checkCatalog(["{n} websites"], { "{n} websites": { other: "{n} वेबसाइटें" } }, { language: "hi" }).broken, []);
});

test("a right-to-left sentence starts in its own letters, whatever its placeholders", () => {
  const starts = (text, key = "Open {page}") => checkCatalog([key], { [key]: text }, { language: "ar", rightToLeft: true }).broken.length;
  assert.equal(starts("{page} مفتوحة"), 0);
  assert.equal(starts("DNS لهذا الموقع {page}"), 1);
  // A name alone is no sentence.
  assert.equal(starts("DNS", "DNS"), 0);
});

test("the panel's catalogs pass the check: nothing broken", () => {
  // Without --strict a missing translation warns and the run still passes.
  const out = execFileSync(process.execPath, [fileURLToPath(new URL("./i18n-check.mjs", import.meta.url))], { encoding: "utf8" });
  assert.match(out, /ar\.json: \d+ sentences, \d+ missing, \d+ not used, 0 broken/);
  assert.match(out, /hi\.json: \d+ sentences, \d+ missing, \d+ not used, 0 broken/);
  assert.match(out, /ur-Latn\.json: \d+ sentences, \d+ missing, \d+ not used, 0 broken/);
});
