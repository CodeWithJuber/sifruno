#!/usr/bin/env node
// Finds the panel's translatable sentences and holds each catalog in
// web/src/locales to them. The sentences are the literal first argument of
// t and tx, of say in a file that imports from lib/i18n, the literal of msg,
// and both literals of tn (web/src/lib/i18n.ts). A sentence with no translation, or an entry no sentence uses, is
// a warning, and an error with --strict. A placeholder that does not match,
// an empty translation, a plural form that is missing, or a right-to-left
// sentence that starts in Latin letters, is always an error.
//
//   node scripts/i18n-check.mjs [--strict] [--list]
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const literal = String.raw`("(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*')`;
const call = (names) => new RegExp(String.raw`(?<![\w.$])(?:${names})(?:<[^>()\n]*>)?\(\s*${literal}`, "g");
const one = call("t|tx|msg");
// say is also a name other files give functions of their own, so it counts
// only in a file that takes the translator's type from lib/i18n.
const said = call("say");
const two = new RegExp(String.raw`(?<![\w.$])tn\(\s*(?:[^,()\n]|\([^()\n]*\))+,\s*${literal}\s*,\s*${literal}`, "g");

const unquote = (text) => JSON.parse(text[0] === '"' ? text : `"${text.slice(1, -1).replace(/\\'/g, "'").replace(/"/g, '\\"')}"`);

// Whole-line comments are skipped, so an example in a comment is no sentence.
const code = (source) => source.replace(/^\s*\/\/.*$/gm, "");

export function sentencesIn(source) {
  const text = code(source);
  const handed = /from "@\/lib\/i18n"/.test(text) ? [...text.matchAll(said)] : [];
  return [...[...text.matchAll(one), ...handed].map((m) => unquote(m[1])), ...[...text.matchAll(two)].flatMap((m) => [unquote(m[1]), unquote(m[2])])];
}

const placeholders = (text) => [...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort().join();

// tn's "one" sentence may leave {n} out of the translation or the English
// ("1 mailbox"), so {n} is not held to match.
const withoutN = (names) => names.split(",").filter((name) => name !== "n").join();

// A translation is one sentence, or one for each plural form of {n}, by
// Intl.PluralRules's names. Each form the language has is needed, except that
// zero and one fall back to other.
const formsOf = (value) => typeof value === "string" ? { "": value } : value !== null && typeof value === "object" && !Array.isArray(value) ? value : { "": "" };
function formProblem(key, value, language) {
  if (formsOf(value) !== value) return "";
  const known = new Intl.PluralRules(language).resolvedOptions().pluralCategories;
  const unknown = Object.keys(formsOf(value)).filter((form) => !known.includes(form));
  const missing = known.filter((form) => form !== "zero" && form !== "one" && !Object.hasOwn(formsOf(value), form));
  return !/\{n\}/.test(key) ? "plural forms for a sentence without {n}" : unknown.length ? `not a plural form of ${language}: ${unknown.join(", ")}` : missing.length ? `plural forms missing: ${missing.join(", ")}` : "";
}

// The browser takes a sentence's direction from its first letter outside the
// placeholders, which are set apart (index.css, "Right to left").
const startsLatin = (text) => /\p{Script=Arabic}|\p{Script=Hebrew}/u.test(text) && /^[^\p{L}]*\p{Script=Latin}/u.test(text.replace(/\{\w+\}|\u2066[^\u2069]*\u2069/g, ""));

export function checkCatalog(sentences, catalog, { language = "en", rightToLeft = false } = {}) {
  const used = new Set(sentences);
  const missing = [...used].filter((s) => !Object.hasOwn(catalog, s));
  const unused = Object.keys(catalog).filter((key) => !used.has(key));
  const broken = [];
  for (const [key, value] of Object.entries(catalog)) {
    const problem = formProblem(key, value, language);
    if (problem) broken.push(`${problem}: ${JSON.stringify(key)}`);
    for (const text of Object.values(formsOf(value))) {
      if (typeof text !== "string" || !text.trim()) broken.push(`empty translation: ${JSON.stringify(key)}`);
      else if (withoutN(placeholders(key)) !== withoutN(placeholders(text))) broken.push(`placeholders differ: ${JSON.stringify(key)} -> ${JSON.stringify(text)}`);
      else if (rightToLeft && startsLatin(text)) broken.push(`starts in Latin letters, so it would be laid out from left to right: ${JSON.stringify(text)}`);
    }
  }
  return { missing, unused, broken };
}

function sources(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return sources(path);
    return /\.tsx?$/.test(entry.name) && !/\.(test|d)\.tsx?$/.test(entry.name) && !path.endsWith(join("lib", "i18n.ts")) ? [path] : [];
  });
}

function main(args) {
  const root = join(dirname(fileURLToPath(import.meta.url)), "..", "web", "src");
  const sentences = [...new Set(sources(root).flatMap((file) => sentencesIn(readFileSync(file, "utf8"))))];
  if (args.includes("--list")) { console.log(JSON.stringify(sentences, null, 2)); return 0; }
  const strict = args.includes("--strict");
  let failed = false;
  const locales = join(root, "locales");
  const list = readFileSync(join(root, "lib", "languages.ts"), "utf8");
  for (const name of readdirSync(locales).filter((n) => n.endsWith(".json")).sort()) {
    const language = name.slice(0, -".json".length);
    const { missing, unused, broken } = checkCatalog(sentences, JSON.parse(readFileSync(join(locales, name), "utf8")), { language, rightToLeft: new RegExp(`code: "${language}",[^}]* dir: "rtl"`).test(list) });
    for (const line of broken) console.log(`${name}: error: ${line}`);
    for (const line of missing) console.log(`${name}: ${strict ? "error" : "warning"}: no translation: ${JSON.stringify(line)}`);
    for (const line of unused) console.log(`${name}: ${strict ? "error" : "warning"}: not used: ${JSON.stringify(line)}`);
    console.log(`${name}: ${sentences.length} sentences, ${missing.length} missing, ${unused.length} not used, ${broken.length} broken`);
    failed ||= broken.length > 0 || (strict && missing.length + unused.length > 0);
  }
  return failed ? 1 : 0;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) process.exitCode = main(process.argv.slice(2));
