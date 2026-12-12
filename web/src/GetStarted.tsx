import { useId, useState } from "react";
import { Link } from "@tanstack/react-router";
import { Circle, CircleCheck, CircleHelp, Clock3, ExternalLink } from "lucide-react";
import { InstallerSteps } from "@/components/command-line";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Progress, ProgressLabel } from "@/components/ui/progress";
import type { Step, StepState } from "@/lib/get-started";
import type { HomeModel } from "@/shell/home-model";
import { linkButton, panel } from "@/WebsitesPage";

// Home's "Get started" list for an admin, one line per step: its state, its
// title, where it stands and one way to do it. The steps and their state
// come from the server's real state (lib/get-started.ts, read by
// shell/use-home.ts); this file only lays them out.

const stateWords: Record<StepState, string> = { done: "Done", todo: "To do", waiting: "Waiting", unknown: "Not checked" };

function StateIcon({ state }: { state: StepState }) {
  const common = "size-5 shrink-0";
  if (state === "done") return <CircleCheck className={`${common} text-success`} aria-hidden="true" />;
  if (state === "waiting") return <Clock3 className={`${common} text-muted-foreground`} aria-hidden="true" />;
  if (state === "unknown") return <CircleHelp className={`${common} text-muted-foreground`} aria-hidden="true" />;
  return <Circle className={`${common} text-muted-foreground`} aria-hidden="true" />;
}

function StepAction({ step, primary, howId, howOpen, onHow }: { step: Step; primary: boolean; howId: string; howOpen: boolean; onHow: () => void }) {
  const action = step.action;
  // A done step needs no button: its screen is in the menu.
  if (!action || step.state === "done") return null;
  const variant = primary ? "default" : "secondary";
  const testId = `get-started-${step.id}-action`;
  if (action.kind === "page") return <Link to={action.to} className={linkButton(variant, "shrink-0", "sm")} data-testid={testId}>{action.label}</Link>;
  if (action.kind === "address") return <a href={action.href} target="_blank" rel="noopener noreferrer" className={linkButton(variant, "shrink-0", "sm")} data-testid={testId} translate="no">
    {action.label}<ExternalLink className="rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> (opens in a new tab)</span>
  </a>;
  return <Button size="sm" variant={variant} className="shrink-0" aria-expanded={howOpen} aria-controls={howId} onClick={onHow} data-testid={testId}>{howOpen ? "Hide the steps" : action.label}</Button>;
}

export function GetStarted({ setup, primaryFromSetup, onHide }: { setup: HomeModel["setup"]; primaryFromSetup: boolean; onHide: () => void }) {
  const [openHow, setOpenHow] = useState<string>();
  const baseId = useId();
  if (!setup.shown) return null;
  const { steps, done, total, complete, next, checking } = setup;
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby={`${baseId}-heading`} data-testid="get-started" data-complete={String(complete)} aria-busy={checking}>
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 pt-4 md:px-6">
      <h2 id={`${baseId}-heading`}>{complete ? "Ready for customers" : "Get started"}</h2>
      {complete && <Button variant="ghost" size="sm" onClick={onHide} data-testid="get-started-hide">Hide this list</Button>}
    </div>
    <Progress value={done} max={total} getAriaValueText={() => `${done} of ${total} steps done`} className="items-baseline px-4 pt-2 md:px-6" data-testid="get-started-progress">
      <ProgressLabel className="sr-only">Ready for customers</ProgressLabel>
      <span className="text-sm text-muted-foreground tabular-nums" aria-live="polite">{done} of {total} done</span>
    </Progress>
    <ol className="mt-3 flex flex-col">
      {steps.map((step) => {
        const howId = `${baseId}-${step.id}-how`;
        const howOpen = openHow === step.id;
        return <li key={step.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 border-t border-border px-4 py-3 md:px-6" data-testid={`get-started-${step.id}`} data-state={step.state}>
          <StateIcon state={step.state} />
          <div className="min-w-0 flex-1 basis-56">
            <h3 className="flex flex-wrap items-center gap-2 text-sm font-medium text-foreground">{step.title}{step.optional && <Badge variant="outline" className="text-muted-foreground">Optional</Badge>}</h3>
            <div className="mt-1 text-sm text-muted-foreground wrap-anywhere" data-testid={`get-started-${step.id}-status`}><span className="sr-only">{stateWords[step.state]}: </span>{step.status}</div>
            {step.action?.kind === "how" && <ol id={howId} hidden={!howOpen} className="mt-2 flex list-decimal flex-col gap-2 ps-6 text-sm text-foreground marker:text-muted-foreground">
              {step.action.lines.map((line, index) => typeof line === "string"
                ? <li key={line} className="wrap-anywhere">{line}</li>
                : <li key={line.command}><InstallerSteps step={line} testId={`get-started-${step.id}-how-${index}`} className="wrap-anywhere" /></li>)}
            </ol>}
          </div>
          <StepAction step={step} primary={primaryFromSetup && step.id === next} howId={howId} howOpen={howOpen} onHow={() => setOpenHow((current) => current === step.id ? undefined : step.id)} />
        </li>;
      })}
    </ol>
  </section>;
}
