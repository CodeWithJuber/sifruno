/// <reference types="vite/client" />

// The locale for numbers and dates when the panel's language sets one
// (lib/languages.ts); undefined is the browser's own. A global, so that the
// files of web/src/lib that import nothing can read it: pass it to every
// Intl formatter and toLocaleString().
declare var panelLocale: string | undefined;
// Sets a written date apart in such a language: it can begin in digits and go
// on in the other direction, and English text around it would mix its parts.
declare var panelDate: ((written: string) => string) | undefined;
