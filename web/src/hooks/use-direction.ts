import { useSyncExternalStore } from "react";

// The reading direction of the page: a right-to-left language sets dir="rtl"
// on <html> (lib/languages.ts).
function subscribe(onChange: () => void) {
  const observer = new MutationObserver(onChange);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ["dir"] });
  return () => observer.disconnect();
}
const read = (): "ltr" | "rtl" => document.documentElement.dir.toLowerCase() === "rtl" ? "rtl" : "ltr";

export function useDirection(): "ltr" | "rtl" {
  return useSyncExternalStore(subscribe, read);
}
