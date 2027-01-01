import { createContext, useContext } from "react";

// What the plan of the website whose panel is open leaves out for this login
// (toolsOffFor in lib/site-page.ts), for the pages drawn inside that panel
// (WebsiteLayout.tsx). Nothing outside a website's panel, and for an admin.
export const PlanToolsOff = createContext<readonly string[]>([]);

export const usePlanToolsOff = (): readonly string[] => useContext(PlanToolsOff);
