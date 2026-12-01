import { useEffect, useRef, useState } from "react";
import { cn } from "cn";
import { CircleCheck, Copy, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { Field, FieldContent, FieldDescription, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { ProblemAlert } from "@/components/problem-alert";
import type { MovePhp, PhpChoice } from "@/lib/migration-php";
import type { Problem } from "@/NewWebsite";

// Parts the "Move a website here" pages share: a card, the outline of the
// move's steps, a problem with its next step and Technical details, a
// command or line to copy, and the PHP choice for a site whose version this
// server does not have yet.

export const movePanel = "rounded-lg border border-border bg-card p-4 md:p-6";

// The move's steps, each with what happens in it, so the person knows where
// they are and what comes next. A done step carries a check and "(done)"
// for a screen reader; the current one is aria-current="step".
export function StepOutline({ steps, current }: { steps: readonly { title: string; what: string }[]; current: number }) {
  return <ol aria-label="Steps of the move" className="flex flex-col gap-3" data-testid="move-steps">
    {steps.map((step, i) => <li key={step.title} aria-current={i === current ? "step" : undefined} className="flex items-start gap-3">
      <span aria-hidden="true" className={cn("flex size-6 shrink-0 items-center justify-center rounded-full border text-xs font-medium tabular-nums",
        i < current ? "border-primary bg-primary text-primary-foreground" : i === current ? "border-primary text-primary" : "border-border text-muted-foreground")}>
        {i < current ? <CircleCheck className="size-4" /> : i + 1}
      </span>
      <span className="flex min-w-0 flex-col gap-1">
        <span className={cn("text-sm", i === current ? "font-medium text-foreground" : "text-muted-foreground")}>{step.title}{i < current && <span className="sr-only"> (done)</span>}</span>
        <span className="text-xs text-muted-foreground"><span className="font-medium">What happens:</span> {step.what}</span>
      </span>
    </li>)}
  </ol>;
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
    <pre id={id} tabIndex={0} dir="ltr" aria-labelledby={`${id}-label`} className="overflow-x-auto rounded-lg border border-border bg-muted p-3 text-start font-mono text-xs whitespace-pre-wrap break-all text-foreground">{value}</pre>
  </div>;
}

// The summary's PHP choice, shown only when the site's version is not
// installed here: install it first, so the site keeps it (the default), or
// run the nearest installed version, with a warning that the site may
// break. Nothing is installed until the move starts.
export function PhpChoiceField({ id, plan, choice, onChoice, disabled }: { id: string; plan: MovePhp; choice: PhpChoice; onChoice: (choice: PhpChoice) => void; disabled?: boolean }) {
  const nearest = plan.php_nearest;
  const chosen = choice === "nearest" && nearest ? "nearest" : "install";
  return <FieldSet className="gap-3 rounded-lg border border-border p-4" data-testid="move-php-choice" data-php={plan.php}>
    <FieldLegend id={`${id}-legend`} variant="label" className="mb-0">PHP {plan.php} is not installed on this server</FieldLegend>
    <FieldDescription className="text-start">Choose how the copy runs before the move starts. Nothing is installed or made until you press Move.</FieldDescription>
    <RadioGroup value={chosen} onValueChange={(value) => onChoice(value === "nearest" ? "nearest" : "install")} disabled={disabled} aria-labelledby={`${id}-legend`}>
      <FieldLabel htmlFor={`${id}-install`}>
        <Field orientation="horizontal">
          <RadioGroupItem value="install" id={`${id}-install`} data-testid="move-php-install" />
          <FieldContent>
            <FieldTitle>Install PHP {plan.php} first (recommended)</FieldTitle>
            <FieldDescription className="text-start">The site keeps its version. Before the account is made, the move installs LiteSpeed's PHP {plan.php} on this server, which takes a few minutes. Other websites here can use it too.</FieldDescription>
          </FieldContent>
        </Field>
      </FieldLabel>
      {nearest && <FieldLabel htmlFor={`${id}-nearest`}>
        <Field orientation="horizontal">
          <RadioGroupItem value="nearest" id={`${id}-nearest`} data-testid="move-php-nearest" />
          <FieldContent>
            <FieldTitle>Use PHP {nearest}, the nearest installed version</FieldTitle>
            <FieldDescription className="text-start">Nothing is installed. Code written for PHP {plan.php} may not work on PHP {nearest}.</FieldDescription>
          </FieldContent>
        </Field>
      </FieldLabel>}
    </RadioGroup>
    {!nearest && <FieldDescription className="text-start">No other PHP version is installed here, so the move installs PHP {plan.php}.</FieldDescription>}
    {chosen === "nearest" && <Alert variant="warning" role="status" data-testid="move-php-warning">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>The site may break on PHP {nearest}</AlertTitle>
      <AlertDescription>
        The move says so in its notes, and cutover stays locked until you have checked every page in the preview and accepted it. You can install PHP {plan.php} later on the website's Settings page and change the site to it.
      </AlertDescription>
    </Alert>}
  </FieldSet>;
}
