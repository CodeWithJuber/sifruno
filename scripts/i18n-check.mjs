#!/usr/bin/env node
// Finds the panel's translatable sentences and holds each catalog in
// web/src/locales to them. The sentences are the literal first argument of
// t and tx, of say in a file that imports from lib/i18n, the literal of msg,
// and both literals of tn (web/src/lib/i18n.ts). A sentence with no translation, or an entry no sentence uses, is
// a warning, and an error with --strict. A placeholder that does not match,
// or an empty translation, is always an error.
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

export function checkCatalog(sentences, catalog) {
  const used = new Set(sentences);
  const missing = [...used].filter((s) => !Object.hasOwn(catalog, s));
  const unused = Object.keys(catalog).filter((key) => !used.has(key));
  const broken = [];
  for (const [key, value] of Object.entries(catalog)) {
    if (typeof value !== "string" || !value.trim()) broken.push(`empty translation: ${JSON.stringify(key)}`);
    else if (withoutN(placeholders(key)) !== withoutN(placeholders(value))) broken.push(`placeholders differ: ${JSON.stringify(key)} -> ${JSON.stringify(value)}`);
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
  for (const name of readdirSync(locales).filter((n) => n.endsWith(".json")).sort()) {
    const { missing, unused, broken } = checkCatalog(sentences, JSON.parse(readFileSync(join(locales, name), "utf8")));
    for (const line of broken) console.log(`${name}: error: ${line}`);
    for (const line of missing) console.log(`${name}: ${strict ? "error" : "warning"}: no translation: ${JSON.stringify(line)}`);
    for (const line of unused) console.log(`${name}: ${strict ? "error" : "warning"}: not used: ${JSON.stringify(line)}`);
    console.log(`${name}: ${sentences.length} sentences, ${missing.length} missing, ${unused.length} not used, ${broken.length} broken`);
    failed ||= broken.length > 0 || (strict && missing.length + unused.length > 0);
  }
  return failed ? 1 : 0;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) process.exitCode = main(process.argv.slice(2));
