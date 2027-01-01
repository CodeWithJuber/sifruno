// The languages the panel has, and the person's choice. The choice is kept in
// this browser (the server has no record of a person's preferences yet). A
// language's catalog is fetched only when it is chosen; English needs none.
// To add a language, add its catalog under ../locales and a line here: a
// right-to-left one says dir "rtl", and the panel's logical CSS follows.
import { setCatalog } from "@/lib/i18n";
import type { Catalog } from "@/lib/i18n";

export const languageKey = "sifruno-language";

interface Language { code: string; name: string; dir: "ltr" | "rtl"; load?: () => Promise<{ default: Catalog }> }

// name: each language in its own words, never translated.
export const languages: readonly Language[] = [
  { code: "en", name: "English", dir: "ltr" },
  { code: "ur-Latn", name: "Roman Urdu", dir: "ltr", load: () => import("../locales/ur-Latn.json") },
  { code: "hi", name: "हिन्दी", dir: "ltr", load: () => import("../locales/hi.json") },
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
  setCatalog(language.code, entries);
}
