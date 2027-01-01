import { useSyncExternalStore } from "react";
import { currentLanguage, subscribe } from "@/lib/i18n";

// The chosen language. A component that calls t() calls this, so it is drawn
// again when the language changes.
export function useLanguage(): string {
  return useSyncExternalStore(subscribe, currentLanguage);
}
