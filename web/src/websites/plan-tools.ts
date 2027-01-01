import { createContext, useContext, useEffect, useState } from "react";
import { toolsOffFor } from "@/lib/site-page";
import { getWebsite } from "@/lib/websites-api";

// What the plan of the website whose panel is open leaves out for this login
// (toolsOffFor in lib/site-page.ts), for the pages drawn inside that panel
// (WebsiteLayout.tsx). Nothing outside a website's panel, and for an admin.
export const PlanToolsOff = createContext<readonly string[]>([]);

export const usePlanToolsOff = (): readonly string[] => useContext(PlanToolsOff);

// The same for a customer's website whose panel is not open (the end of New
// website): one read of it. Nothing without an id, until it is read, and
// when it could not be: the pages say so themselves then.
export function useReadToolsOff(accountId: string | undefined): readonly string[] {
  const [off, setOff] = useState<readonly string[]>([]);
  useEffect(() => {
    setOff([]);
    if (!accountId) return;
    const controller = new AbortController();
    getWebsite(accountId, { signal: controller.signal }).then((site) => { if (!controller.signal.aborted) setOff(toolsOffFor(site, true)); }, () => {});
    return () => controller.abort();
  }, [accountId]);
  return off;
}
