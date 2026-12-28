import { useEffect, useRef, useState } from "react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { stateDone, stateFailed, rowProblemWhat } from "@/lib/website-rows";
import { setWebsiteState } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { useAnnouncer, useChange } from "@/websites/state";
import { useViewAsCustomer } from "@/websites/use-website";
import { Outcome, ReasonWarning, SuspendDialog } from "@/WebsitesPage";

// What the search (Ctrl+K) was asked to do, run the way the buttons do it:
// Suspend asks its question first (SuspendDialog), Resume and View as
// customer have none. The outcome shows above the page.
export type PaletteActionAsked =
  | { verb: "view-as"; username: string }
  | { verb: "suspend" | "resume"; site: Website };

export default function PaletteAction({ asked }: { asked: PaletteActionAsked }) {
  const { refresh } = useShell();
  const { text: said, announcer } = useAnnouncer();
  const change = useChange<"state">(announcer);
  const view = useViewAsCustomer();
  const [asking, setAsking] = useState(asked.verb === "suspend");
  const [warning, setWarning] = useState("");
  const started = useRef(false);
  const setState = (site: Website, state: "suspended" | "active", body: { reason?: string } = {}) => {
    void change.run("state", stateFailed(state), () => setWebsiteState(site, state, body), (next) => {
      // The page behind reads the website again.
      refresh();
      setWarning(next.suspension_warning ?? "");
      return next.suspension_warning ? "" : stateDone(next.domain, next.state, next.suspension?.reason);
    });
  };
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    if (asked.verb === "view-as") void view.open(asked.username);
    else if (asked.verb === "resume") setState(asked.site, "active");
  }, []);
  const failure = change.failed("state");
  const state = asked.verb === "resume" ? "active" : "suspended";
  return <div className="mb-4 flex flex-col gap-2 empty:hidden" data-testid="palette-action">
    <div className="sr-only" role="status" aria-live="polite">{said}</div>
    {asked.verb !== "view-as" && change.busy === "state" && <div className="text-sm text-muted-foreground" role="status">{asked.verb === "suspend" ? "Suspending" : "Resuming"} {asked.site.domain}…</div>}
    <Outcome text={change.said("state")} testId="palette-action-outcome" />
    {warning && <ReasonWarning text={warning} testId="palette-action-warning" />}
    {failure && asked.verb !== "view-as" && <ProblemAlert testId="palette-action-problem" problem={{ ...failure, what: rowProblemWhat(failure.what, asked.site.domain, state) }}
      retryLabel="Read the website again" onReload={() => { change.reset(); refresh(); }} />}
    {view.problem && <ProblemAlert problem={view.problem} testId="palette-action-problem"><Button variant="outline" size="sm" onClick={view.dismiss}>Dismiss</Button></ProblemAlert>}
    {asked.verb === "suspend" && <SuspendDialog open={asking} onOpenChange={setAsking} domain={asked.site.domain} onConfirm={(body) => setState(asked.site, "suspended", body)} />}
  </div>;
}
