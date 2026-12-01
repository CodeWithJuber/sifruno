import { useEffect, useRef, useState } from "react";
import type { ReactNode, Ref } from "react";
import { useBlocker } from "@tanstack/react-router";
import { cn } from "cn";
import { Check, Copy, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { Field, FieldContent, FieldDescription, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { ProblemAlert } from "@/components/problem-alert";
import type { HostKey } from "@/lib/migration-api";
import type { MovePhp, PhpChoice } from "@/lib/migration-php";
import type { MoveStep } from "@/lib/move-page";
import type { Problem } from "@/NewWebsite";

// Parts the "Move a website here" pages share: one step of a move as a
// card (step bar, title, one line, the form, How this works), the stop
// confirmation, a problem with its next step, a line to copy, the old
// server's SSH key to pick, and the PHP choice for a website whose version
// this server does not have yet.

export const movePanel = "rounded-lg border border-border bg-card p-4 md:p-6";

// After a refused submit, focus goes to the first field with an error, so
// the person and a screen reader land on what to fix. Pass the ids of the
// invalid fields in order (false for a valid one).
export function focusFirst(...ids: (string | false | undefined)[]) {
  const id = ids.find(Boolean);
  if (id) requestAnimationFrame(() => document.getElementById(id)?.focus());
}

// ---- Stand-ins for the shared modules root is adding ------------------------
// ux-common "Reuse first" fixes one formatter, one leave guard and one
// status light for the whole panel: lib/format.ts (formatBytes,
// formatDateTime), lib/leave-guard.ts (useLeaveGuard) and
// components/ui/status-light.tsx (StatusLight). They have not landed yet, so
// these keep the same names and contract; when they land, import them
// instead and delete this block.
const byteUnits = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
export function formatBytes(bytes: number): string {
  let n = Math.max(0, bytes), unit = 0;
  while (n >= 1024 && unit < byteUnits.length - 1) { n /= 1024; unit++; }
  return `${new Intl.NumberFormat(undefined, { maximumFractionDigits: unit === 0 || n >= 100 ? 0 : 1 }).format(n)} ${byteUnits[unit]}`;
}
export function formatDateTime(value: string | Date, style: "date" | "time" | "datetime" = "datetime"): string {
  const date = typeof value === "string" ? new Date(value) : value;
  if (Number.isNaN(date.getTime())) return "";
  const options: Intl.DateTimeFormatOptions = style === "date" ? { dateStyle: "medium" } : style === "time" ? { timeStyle: "short" } : { dateStyle: "medium", timeStyle: "short" };
  return new Intl.DateTimeFormat(undefined, options).format(date);
}
export function useLeaveGuard(when: boolean, message: string): void {
  useBlocker({ shouldBlockFn: () => when && !window.confirm(message), enableBeforeUnload: () => when });
}
export type StatusTone = "success" | "warning" | "danger" | "info" | "neutral";
const toneDot: Record<StatusTone, string> = { success: "bg-success", warning: "bg-warning", danger: "bg-destructive", info: "bg-primary", neutral: "bg-muted-foreground" };
export function StatusLight({ tone, label, at, className }: { tone: StatusTone; label: string; at?: string | Date; className?: string }) {
  const time = at ? formatDateTime(at, "time") : "";
  return <span className={cn("inline-flex min-w-0 items-center gap-2 text-sm", className)} data-tone={tone}>
    <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-full", toneDot[tone])} />
    <span className="min-w-0 font-medium text-foreground">{label}</span>
    {time && <span className="font-mono text-xs text-muted-foreground tabular-nums">· checked {time}</span>}
  </span>;
}
// ---- End of the stand-ins ---------------------------------------------------

// Where the person is: on a phone the current step with "Step 2 of 5", from
// the sm width up every step's short title. A done step carries a check and
// "(done)" for a screen reader; the current one is aria-current="step".
export function StepBar({ steps, current }: { steps: readonly MoveStep[]; current: number }) {
  return <ol aria-label="Steps of the move" className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs" data-testid="move-steps">
    {steps.map((step, i) => <li key={step.title} aria-current={i === current ? "step" : undefined} className={cn("items-center gap-2", i === current ? "flex" : "hidden sm:flex")}>
      <span aria-hidden="true" className={cn("flex size-6 shrink-0 items-center justify-center rounded-full border font-medium tabular-nums",
        i < current ? "border-primary bg-primary text-primary-foreground" : i === current ? "border-primary text-primary" : "border-border text-muted-foreground")}>
        {i < current ? <Check className="size-4" /> : i + 1}
      </span>
      <span className={i === current ? "font-medium text-foreground" : "text-muted-foreground"}>
        {i === current && <span className="sm:hidden">Step {i + 1} of {steps.length}: </span>}{step.title}{i < current && <span className="sr-only"> (done)</span>}
      </span>
    </li>)}
  </ol>;
}

// The longer story behind the steps, folded away: one line per step, and
// anything else the move's kind needs said.
export function HowItWorks({ steps, children }: { steps: readonly MoveStep[]; children?: ReactNode }) {
  return <details className="text-sm" data-testid="move-how">
    <summary className="w-fit cursor-pointer py-1 text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">How this works</summary>
    <div className="mt-3 flex flex-col gap-3">
      <ol className="flex list-decimal flex-col gap-2 ps-6">
        {steps.map((step) => <li key={step.title}><span className="font-medium text-foreground">{step.title}:</span> {step.what}</li>)}
      </ol>
      {children && <div className="flex flex-col gap-2 text-foreground">{children}</div>}
    </div>
  </details>;
}

// One step of a move: the step bar, a title that takes focus when the step
// appears, at most one short line, what the step asks for, and How this
// works at the end, where it does not push the step's action down.
export function MoveStage({ steps, current, title, lead, headingRef, testId, how, children }: {
  steps: readonly MoveStep[]; current: number; title: ReactNode; lead?: ReactNode; headingRef: Ref<HTMLHeadingElement>; testId: string; how?: ReactNode; children: ReactNode;
}) {
  return <section className={`${movePanel} flex flex-col gap-6`} aria-labelledby={`${testId}-heading`} data-testid={testId}>
    <div className="flex flex-col gap-3">
      <StepBar steps={steps} current={current} />
      <div className="flex flex-col gap-1">
        <h2 id={`${testId}-heading`} ref={headingRef} tabIndex={-1} className="break-words text-pretty outline-none">{title}</h2>
        {lead && <p>{lead}</p>}
      </div>
    </div>
    {children}
    <HowItWorks steps={steps}>{how}</HowItWorks>
  </section>;
}

// Stopping a move throws away what was set up for it, so it asks first and
// names what goes. "Keep going" has focus, so Enter never stops by accident;
// Base UI returns focus to the Stop button when the dialog closes.
export function StopConfirm({ label, title, what, busy, onStop, testId }: { label: string; title: string; what: string; busy: boolean; onStop: () => void; testId: string }) {
  const [open, setOpen] = useState(false);
  return <Dialog open={open} onOpenChange={setOpen}>
    <DialogTrigger disabled={busy} render={<Button type="button" variant="destructive" data-testid={testId} />}>{label}</DialogTrigger>
    <DialogContent showCloseButton={false} data-testid={`${testId}-confirm`}>
      <DialogHeader>
        <DialogTitle>{title}</DialogTitle>
        <DialogDescription className="text-start">{what}</DialogDescription>
      </DialogHeader>
      <DialogFooter>
        <Button type="button" variant="outline" autoFocus onClick={() => setOpen(false)}>Keep going</Button>
        <Button type="button" variant="destructive" onClick={() => { setOpen(false); onStop(); }} data-testid={`${testId}-yes`}>{label}</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

// Every failure on the move pages is the panel's problem alert: what
// happened, why, the next step and Technical details closed, with Try again
// when running the step once more can help.
export function ProblemBox({ problem, onRetry }: { problem: Problem; onRetry?: () => void }) {
  return <ProblemAlert problem={problem} onRetry={onRetry} testId="move-problem" />;
}

// A command or line to copy, with a button whose result is announced in a
// status bubble beside it (never inside the button, whose children are not
// announced). Copying again is allowed at any time.
export function CopyBlock({ id, label, value }: { id: string; label: string; value: string }) {
  const [message, setMessage] = useState("");
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const copy = async () => {
    window.clearTimeout(timer.current);
    setMessage("");
    let ok = true;
    try { await navigator.clipboard.writeText(value); } catch { ok = false; }
    requestAnimationFrame(() => setMessage(ok ? "Copied" : "Copy failed: select the text and copy it yourself"));
    timer.current = window.setTimeout(() => setMessage(""), 2500);
  };
  return <div className="flex flex-col gap-2">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <span id={`${id}-label`} className="text-sm font-medium">{label}</span>
      <span className="flex items-center gap-2">
        <span role="status" className="text-xs text-muted-foreground">{message}</span>
        <Button type="button" variant="outline" size="sm" onClick={() => void copy()} aria-describedby={`${id}-label`} data-testid={`${id}-copy`}><Copy aria-hidden="true" data-icon="inline-start" />Copy</Button>
      </span>
    </div>
    {/* A command reads left to right in any page direction. */}
    <pre id={id} tabIndex={0} dir="ltr" translate="no" aria-labelledby={`${id}-label`} className="overflow-x-auto rounded-lg border border-border bg-muted p-3 text-start font-mono text-xs whitespace-pre-wrap break-all text-foreground">{value}</pre>
  </div>;
}

// The old server's SSH keys as the panel read them, for the person to pick
// the one the old server prints. Nothing is sent before one is confirmed.
export function FingerprintChoice({ keys, value, onChange, label }: { keys: HostKey[]; value: string; onChange: (fingerprint: string) => void; label: string }) {
  return <RadioGroup value={value} onValueChange={(next) => onChange(String(next))} aria-labelledby="move-fp-legend" aria-describedby="move-fp-help">
    <div id="move-fp-legend" className="text-sm font-medium">{label}</div>
    <p id="move-fp-help" className="text-sm">On the old server, run <code translate="no">ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code> and pick the same line. None matches? Stop the move.</p>
    {keys.map((key) => <FieldLabel key={key.fingerprint} htmlFor={`fp-${key.type}`}>
      <Field orientation="horizontal">
        <RadioGroupItem value={key.fingerprint} id={`fp-${key.type}`} data-testid={`move-fp-${key.type}`} />
        <FieldContent>
          <FieldTitle>{key.type}</FieldTitle>
          <FieldDescription className="font-mono text-xs break-all text-start" translate="no">{key.fingerprint}</FieldDescription>
        </FieldContent>
      </Field>
    </FieldLabel>)}
  </RadioGroup>;
}

// The summary's PHP choice, shown only when the website's version is not
// installed here: install it first, so the website keeps it (the default),
// or run the nearest installed version, with a warning that the website
// may break. Nothing is installed until the move starts.
export function PhpChoiceField({ id, plan, choice, onChoice, disabled }: { id: string; plan: MovePhp; choice: PhpChoice; onChoice: (choice: PhpChoice) => void; disabled?: boolean }) {
  const nearest = plan.php_nearest;
  const chosen = choice === "nearest" && nearest ? "nearest" : "install";
  return <FieldSet className="gap-3 rounded-lg border border-border p-4" data-testid="move-php-choice" data-php={plan.php}>
    <FieldLegend id={`${id}-legend`} variant="label" className="mb-0">PHP {plan.php} is not on this server</FieldLegend>
    <FieldDescription className="text-start">Nothing is installed until you press Move.</FieldDescription>
    <RadioGroup value={chosen} onValueChange={(value) => onChoice(value === "nearest" ? "nearest" : "install")} disabled={disabled} aria-labelledby={`${id}-legend`}>
      <FieldLabel htmlFor={`${id}-install`}>
        <Field orientation="horizontal">
          <RadioGroupItem value="install" id={`${id}-install`} data-testid="move-php-install" />
          <FieldContent>
            <FieldTitle>Install PHP {plan.php} first (recommended)</FieldTitle>
            <FieldDescription className="text-start">The website keeps its version. Takes a few minutes; other websites can use it too.</FieldDescription>
          </FieldContent>
        </Field>
      </FieldLabel>
      {nearest && <FieldLabel htmlFor={`${id}-nearest`}>
        <Field orientation="horizontal">
          <RadioGroupItem value="nearest" id={`${id}-nearest`} data-testid="move-php-nearest" />
          <FieldContent>
            <FieldTitle>Use PHP {nearest}, already installed</FieldTitle>
            <FieldDescription className="text-start">Code written for PHP {plan.php} may not work on it.</FieldDescription>
          </FieldContent>
        </Field>
      </FieldLabel>}
    </RadioGroup>
    {!nearest && <FieldDescription className="text-start">No other PHP version is installed here, so the move installs PHP {plan.php}.</FieldDescription>}
    {chosen === "nearest" && <Alert variant="warning" role="status" data-testid="move-php-warning">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>The website may break on PHP {nearest}</AlertTitle>
      <AlertDescription>
        Cutover stays locked until you check the copy and accept it. You can install PHP {plan.php} later in the website's Settings.
      </AlertDescription>
    </Alert>}
  </FieldSet>;
}
