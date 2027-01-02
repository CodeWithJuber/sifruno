import { Circle, CircleCheck, CircleMinus, CircleX, Undo2 } from "lucide-react";
import { Disclosure } from "@/components/disclosure";

// The steps of making a website, as the server's job has them: on New website,
// and on Servers for one that another server makes.
export type StepState = "pending" | "running" | "done" | "failed" | "undone" | "skipped";
export interface ShownStep { title: string; state: StepState; message: string; technical?: string }

// "stopped": a step still marked running on a job that has ended, for example
// one interrupted by a panel restart.
type ShownState = StepState | "stopped";
const stepLabels: Record<ShownState, string> = { pending: "Waiting", running: "In progress", done: "Done", failed: "Failed", undone: "Undone", skipped: "Skipped", stopped: "Stopped" };
function StepIcon({ state }: { state: ShownState }) {
  // The state is written for every step, so icons are decorative.
  if (state === "running") return <progress className="wizard-spinner translate-y-0.5 text-primary" aria-hidden="true" />;
  const Icon = { pending: Circle, done: CircleCheck, failed: CircleX, undone: Undo2, skipped: CircleMinus, stopped: CircleMinus }[state];
  const tone = state === "done" ? "text-success" : state === "failed" ? "text-destructive" : "text-muted-foreground";
  return <Icon className={`size-4 shrink-0 translate-y-0.5 ${tone}`} aria-hidden="true" />;
}

// One list, one line a step. The icon says done, running and waiting; the
// other states are also written out.
const plain: readonly ShownState[] = ["pending", "running", "done"];
export function StepList({ steps, ended }: { steps: readonly ShownStep[]; ended: boolean }) {
  // role="list" keeps list semantics in Safari once list markers are removed.
  return <ol role="list" aria-label="Steps" className="flex flex-col gap-3" data-testid="job-steps">
    {steps.map((step, i) => {
      const state: ShownState = ended && step.state === "running" ? "stopped" : step.state;
      return <li key={i} aria-current={state === "running" ? "step" : undefined} data-state={state} className="flex items-start gap-3 text-sm">
        <StepIcon state={state} />
        <div className="min-w-0 flex-1">
          <span className={state === "running" ? "font-semibold text-foreground" : state === "pending" || state === "skipped" ? "text-muted-foreground" : "text-foreground"}>{step.title}</span>
          <span className={plain.includes(state) ? "sr-only" : state === "failed" ? "text-destructive" : "text-muted-foreground"}> · {stepLabels[state]}</span>
          {step.message && <div className="break-words text-muted-foreground">{step.message}</div>}
          {step.technical && <Disclosure label="Technical details" technical className="mt-1">{step.technical}</Disclosure>}
        </div>
      </li>;
    })}
  </ol>;
}
