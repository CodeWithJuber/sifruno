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

test("the panel's catalogs pass the check: nothing broken", () => {
  // Without --strict a missing translation warns and the run still passes.
  const out = execFileSync(process.execPath, [fileURLToPath(new URL("./i18n-check.mjs", import.meta.url))], { encoding: "utf8" });
  assert.match(out, /hi\.json: \d+ sentences, \d+ missing, \d+ not used, 0 broken/);
  assert.match(out, /ur-Latn\.json: \d+ sentences, \d+ missing, \d+ not used, 0 broken/);
});
