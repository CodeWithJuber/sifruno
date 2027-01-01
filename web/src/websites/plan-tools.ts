import { createContext, useContext, useEffect, useState } from "react";
import { toolsOffFor } from "@/lib/site-page";
import { getWebsite } from "@/lib/websites-api";
import type { WebsitePlan } from "@/lib/websites-api";
import { planRoom } from "@/lib/plan-counts";
import type { PlanCount, PlanRoom } from "@/lib/plan-counts";
import { hostLabel } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { useHostName } from "./state";

// What the plan of the website whose panel is open leaves out for this login
// (toolsOffFor in lib/site-page.ts), for the pages drawn inside that panel
// (WebsiteLayout.tsx). Nothing outside a website's panel, and for an admin.
export const PlanToolsOff = createContext<readonly string[]>([]);

export const usePlanToolsOff = (): readonly string[] => useContext(PlanToolsOff);

// The plan of the website whose panel is open, as it was last read, and where
// the website stands to one of its numbers. The server counts again when one
// more is asked for.
export const PlanOfWebsite = createContext<WebsitePlan | undefined>(undefined);

export function usePlanRoom(id: PlanCount, has: number): PlanRoom | undefined {
  const { viewer } = useShell();
  const hostName = useHostName();
  return planRoom(useContext(PlanOfWebsite), id, has, viewer.restricted, hostLabel(hostName));
}

// The number itself where the server refuses more than that: for a customer.
export function usePlanMost(id: PlanCount): number | undefined {
  const { viewer } = useShell();
  const plan = useContext(PlanOfWebsite);
  return viewer.restricted ? plan?.[id] || undefined : undefined;
}

// What the plan leaves out for a customer's website whose panel is not open
// (the end of New website): one read of it. Nothing without an id, until it is read, and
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
