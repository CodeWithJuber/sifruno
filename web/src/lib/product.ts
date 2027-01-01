// What the panel calls itself: Sifruno, or the brand its host or reseller set
// (brand.ts), for page titles and for the sentences that name it. The shell
// sets it (shell/AppShell.tsx); a screen reads it with useProductName
// (hooks/use-product-name.ts). This file has no imports, as i18n.ts has none.

const own = "Sifruno";
let name = own;
const listeners = new Set<() => void>();

// The name, or "" while it is not known whose it is: a page then names
// nobody rather than the wrong one.
export const productName = (): string => name;
export const isBranded = (): boolean => name !== own;

// undefined: Sifruno itself.
export function setProductName(next: string | undefined): void {
  const value = next ?? own;
  if (value === name) return;
  name = value;
  for (const listener of [...listeners]) listener();
}

export function subscribeProductName(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

// A browser tab's title: "Databases · example.com · Sifruno".
export const titleOf = (...parts: string[]): string => [...parts, name].filter(Boolean).join(" · ");

// A sentence that names Sifruno, the server's own included, as a customer of
// a brand reads it. Paths and service names ("sifruno.service") are not the
// name and stay.
export const brandWords = (text: string): string => isBranded() ? text.replace(/\bSifruno\b/g, () => name || "this panel") : text;
