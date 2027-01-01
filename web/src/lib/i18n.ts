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
export type Catalog = Readonly<Record<string, string>>;

let language = "en";
let catalog: Catalog = {};
const listeners = new Set<() => void>();

export const currentLanguage = (): string => language;

export function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

// An empty catalog is English.
export function setCatalog(code: string, entries: Catalog = {}): void {
  language = code;
  catalog = entries;
  for (const listener of [...listeners]) listener();
}

const placeholder = /\{(\w+)\}/g;

const lookUp = (english: string): string => (Object.hasOwn(catalog, english) && catalog[english]) || english;

// A placeholder with no value is left as written, so it is seen and fixed.
export const t: Say = (english, params) => {
  const text = lookUp(english);
  return params ? text.replace(placeholder, (whole, name: string) => Object.hasOwn(params, name) ? String(params[name]) : whole) : text;
};

// One or many: tn(n, "1 mailbox", "{n} mailboxes"). {n} is the number.
export function tn(n: number, one: string, many: string, params?: Params): string {
  return t(n === 1 ? one : many, { n, ...params });
}

// A sentence with parts that are not text (a name in <bdi>, a link): the
// translation's words in its own order, with each part in its place. The
// caller gives each element its key.
export function tx<Part>(english: string, params: Readonly<Record<string, Part>>): (string | Part)[] {
  return lookUp(english).split(placeholder).map((piece, index) => index % 2 === 0 ? piece : Object.hasOwn(params, piece) ? params[piece] : `{${piece}}`).filter((piece) => piece !== "");
}
