// The panel's own small translation layer. The English sentence is the key,
// as gettext does: t("Make several"), t("Made {n} mailboxes.", { n }). A
// sentence with no translation stays English, never empty. This file has no
// imports, so node tests load it by a data: URL; the catalogs are loaded in
// languages.ts. A screen that calls t() also calls useLanguage()
// (hooks/use-language.ts), so that it is drawn again when the language
// changes. scripts/i18n-check.mjs finds the sentences by these names: t, tn,
// tx, say (the same t handed to a lib file) and msg (a sentence kept as
// data, translated where it is drawn).

export type Params = Readonly<Record<string, string | number>>;
export type Say = (english: string, params?: Params) => string;
// A sentence with {n} in it may have a translation for each plural form of
// the language, by the names Intl.PluralRules gives them: Arabic counts in
// six ("zero", "one", "two", "few", "many", "other").
export type Forms = Readonly<Partial<Record<Intl.LDMLPluralRule, string>>>;
export type Catalog = Readonly<Record<string, string | Forms>>;
export type Direction = "ltr" | "rtl";

let language = "en";
let catalog: Catalog = {};
let rightToLeft = false;
let plurals: Intl.PluralRules | undefined;
const listeners = new Set<() => void>();

export const currentLanguage = (): string => language;

export function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

// An empty catalog is English.
export function setCatalog(code: string, entries: Catalog = {}, direction: Direction = "ltr"): void {
  language = code;
  catalog = entries;
  rightToLeft = direction === "rtl";
  plurals = undefined;
  for (const listener of [...listeners]) listener();
}

const placeholder = /\{(\w+)\}/g;

// n picks the plural form; a form that is missing falls back to "other".
function lookUp(english: string, n?: unknown): string {
  const found = Object.hasOwn(catalog, english) ? catalog[english] : undefined;
  if (typeof found !== "object") return found || english;
  plurals ??= new Intl.PluralRules(language);
  return (typeof n === "number" && found[plurals.select(n)]) || found.other || english;
}

// In a right-to-left sentence a name, a size or an address keeps its own
// direction: U+2068 and U+2069 set it apart, as <bdi> does in markup, so
// "1.2 GB" is not turned round and a full stop stays at the sentence's end.
const apart = (value: string | number): string => rightToLeft && typeof value === "string" && value !== "" ? `\u2068${value}\u2069` : String(value);

// A placeholder with no value is left as written, so it is seen and fixed.
export const t: Say = (english, params) => {
  const text = lookUp(english, params?.n);
  return params ? text.replace(placeholder, (whole, name: string) => Object.hasOwn(params, name) ? apart(params[name]) : whole) : text;
};

// One or many: tn(n, "1 mailbox", "{n} mailboxes"). {n} is the number.
export function tn(n: number, one: string, many: string, params?: Params): string {
  return t(n === 1 ? one : many, { n, ...params });
}

// A sentence with parts that are not text (a name in <bdi>, a link): the
// translation's words in its own order, with each part in its place. The
// caller gives each element its key.
export function tx<Part>(english: string, params: Readonly<Record<string, Part>>): (string | Part)[] {
  return lookUp(english, params.n).split(placeholder).map((piece, index) => {
    if (index % 2 === 0) return piece;
    const part = Object.hasOwn(params, piece) ? params[piece] : `{${piece}}`;
    return typeof part === "string" ? apart(part) : part;
  }).filter((piece) => piece !== "");
}
