import { useEffect, useSyncExternalStore } from "react";
import { productName, subscribeProductName, titleOf } from "@/lib/product";

// What the panel calls itself here (lib/product.ts); the screen is drawn again
// when that changes.
export function useProductName(): string {
  return useSyncExternalStore(subscribeProductName, productName);
}

// Names the browser tab after a page's section and its website, once the
// website is known. The shell names it after the page in its own effect, which
// runs after this one, so this waits for that.
export function usePageTitle(section: string, domain: string | undefined): void {
  const product = useProductName();
  useEffect(() => {
    if (domain) queueMicrotask(() => { document.title = titleOf(section, domain); });
  }, [section, domain, product]);
}
