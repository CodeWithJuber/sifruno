// The languages the panel has, and the person's choice. The choice is kept in
// this browser (the server has no record of a person's preferences yet). A
// language's catalog is fetched only when it is chosen; English needs none.
// To add a language, add its catalog under ../locales and a line here: a
// right-to-left one says dir "rtl", and the panel's logical CSS follows
// (docs/translations.md, "A right-to-left language").
import { setCatalog } from "@/lib/i18n";
import type { Catalog, Direction } from "@/lib/i18n";

export const languageKey = "sifruno-language";

// locale: how numbers and dates are written, where the browser's own would
// not do. Arabic has digits of its own in some countries, and the panel's
// addresses, sizes and versions are in Latin ones: so are all its figures. A
// time has 24 hours, as the letter for morning or evening would turn round
// an English sentence it stands in.
interface Language { code: string; name: string; dir: Direction; locale?: string; load?: () => Promise<{ default: Catalog }> }

// name: each language in its own words, never translated.
export const languages: readonly Language[] = [
  { code: "en", name: "English", dir: "ltr" },
  { code: "ur-Latn", name: "Roman Urdu", dir: "ltr", load: () => import("../locales/ur-Latn.json") },
  { code: "hi", name: "हिन्दी", dir: "ltr", load: () => import("../locales/hi.json") },
  { code: "ar", name: "العربية", dir: "rtl", locale: "ar-u-ca-gregory-hc-h23-nu-latn", load: () => import("../locales/ar.json") },
];

export function storedLanguage(): string {
  return chosenLanguage() ?? "en";
}

function chosenLanguage(): string | undefined {
  try {
    const code = localStorage.getItem(languageKey);
    if (languages.some((language) => language.code === code)) return code as string;
  } catch { /* Storage refused: none was chosen. */ }
  return undefined;
}

// A page for visitors (the status page): the language chosen in this browser,
// else the first one the browser asks for that the panel has, else English.
// The panel's Urdu is Roman Urdu, so a browser set to Urdu gets that.
export function visitorLanguage(asked: readonly string[] = navigator.languages ?? []): string {
  const chosen = chosenLanguage();
  if (chosen) return chosen;
  for (const tag of asked) {
    const base = tag.toLowerCase().split("-")[0];
    const found = languages.find((language) => language.code.toLowerCase().split("-")[0] === base);
    if (found) return found.code;
  }
  return "en";
}

// The choice asked for last; an older catalog that arrives late is dropped.
let asked = 0;

// Rejects when the catalog could not be fetched; the language then stays.
// keep false: for now only, for a language the person did not choose.
export async function chooseLanguage(code: string, keep = true): Promise<void> {
  const language = languages.find((entry) => entry.code === code) ?? languages[0];
  const turn = ++asked;
  const entries = language.load ? (await language.load()).default : undefined;
  if (turn !== asked) return;
  document.documentElement.lang = language.code;
  document.documentElement.dir = language.dir;
  if (keep) try { localStorage.setItem(languageKey, language.code); } catch { /* The choice then lasts until reload. */ }
  globalThis.panelLocale = language.locale;
  globalThis.panelDate = language.dir === "rtl" ? (written) => `\u2068${written}\u2069` : undefined;
  setCatalog(language.code, entries, language.dir);
}
