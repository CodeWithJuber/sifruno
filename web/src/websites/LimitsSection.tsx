import type { WebsiteDetail } from "@/lib/websites-api";
import type { Announcer } from "./state";

// The Settings tab's Limits: how many processes, how much memory and how
// much CPU a website may use at one time, with the form that changes them.
// The website page shows it to a viewer who may change an account's plan
// (the server's admin). The limits unit of batch ux-admin-jobs fills it in;
// until then it shows nothing.
export interface LimitsSectionProps {
  site: WebsiteDetail;
  // The website as the server now has it, after a change.
  onChanged: (site: WebsiteDetail) => void;
  // Read the website again: after a change whose answer is not a website.
  onReload: () => void;
  announcer: Announcer;
}

export function LimitsSection(_props: LimitsSectionProps) {
  return null;
}
