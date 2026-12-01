import { useEffect, useRef, useState } from "react";
import { CircleAlert, Copy, RefreshCw, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import type { MovePhp, PhpChoice } from "@/lib/migration-php";
import { Explanation, TechnicalDetails } from "@/NewWebsite";
import type { Problem } from "@/NewWebsite";

// Parts the "Move a website here" pages share: a problem with its next
// step and Technical details, a command or line to copy, and the PHP
// choice for a site whose version this server does not have yet.

export function ProblemBox({ problem, onRetry }: { problem: Problem; onRetry?: () => void }) {
  return <Alert className="text-start" data-testid="move-problem">
    <CircleAlert aria-hidden="true" />
    <AlertTitle>{problem.what}</AlertTitle>
    <AlertDescription className="text-start text-foreground">
      <Explanation problem={problem} />
      <TechnicalDetails className="mt-3">{problem.technical}</TechnicalDetails>
      {onRetry && <Button variant="outline" size="sm" className="mt-3" onClick={onRetry}><RefreshCw aria-hidden="true" />Try again</Button>}
    </AlertDescription>
  </Alert>;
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
        <Button type="button" variant="outline" size="sm" onClick={() => void copy()} aria-describedby={`${id}-label`} data-testid={`${id}-copy`}><Copy aria-hidden="true" />Copy</Button>
      </span>
    </div>
    <pre id={id} tabIndex={0} aria-labelledby={`${id}-label`} className="overflow-x-auto rounded-md border border-border bg-muted p-3 font-mono text-xs whitespace-pre-wrap break-all">{value}</pre>
  </div>;
}

// The summary's PHP choice, shown only when the site's version is not
// installed here: install it first, so the site keeps it (the default), or
// run the nearest installed version, with a warning that the site may
// break. Nothing is installed until the move starts.
export function PhpChoiceField({ id, plan, choice, onChoice, disabled }: { id: string; plan: MovePhp; choice: PhpChoice; onChoice: (choice: PhpChoice) => void; disabled?: boolean }) {
  const nearest = plan.php_nearest;
  const chosen = choice === "nearest" && nearest ? "nearest" : "install";
  return <FieldSet className="gap-3 rounded-md border border-border p-4" data-testid="move-php-choice" data-php={plan.php}>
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
    {chosen === "nearest" && <Alert className="text-start" data-testid="move-php-warning">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>The site may break on PHP {nearest}</AlertTitle>
      <AlertDescription className="text-start text-foreground">
        The move says so in its notes, and cutover stays locked until you have checked every page in the preview and accepted it. You can install PHP {plan.php} later on the website's Settings page and change the site to it.
      </AlertDescription>
    </Alert>}
  </FieldSet>;
}
