import { Fragment, useEffect, useRef, useState } from "react";
import { Copy } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { InstallerStep } from "@/lib/dns-help";

// A command to run on the server, in a block of its own with a button that
// copies it whole. It reads left to right in any page direction and is not
// translated. It breaks only between its words, so a flag such as
// --acme-email is never split across lines; a word longer than the line
// breaks inside itself instead of running off the screen. Copying says
// what happened in a status beside the button, never inside it.
export function CommandLine({ command, testId }: { command: string; testId: string }) {
  const [message, setMessage] = useState("");
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const copy = async () => {
    window.clearTimeout(timer.current);
    setMessage("");
    let ok = true;
    try { await navigator.clipboard.writeText(command); } catch { ok = false; }
    requestAnimationFrame(() => setMessage(ok ? "Copied" : "Copying did not work here. Select the command and copy it."));
    timer.current = window.setTimeout(() => setMessage(""), 2500);
  };
  return <div className="flex min-w-0 flex-col items-start gap-1.5">
    <code dir="ltr" translate="no" className="block w-full rounded-lg border border-border bg-muted px-3 py-2 text-start font-mono text-xs text-foreground" data-testid={testId}>
      {command.split(" ").map((word, index) => <Fragment key={index}>{index > 0 && " "}<span className="inline-block max-w-full wrap-anywhere">{word}</span></Fragment>)}
    </code>
    <span className="flex flex-wrap items-center gap-2">
      <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" onClick={() => void copy()} data-testid={`${testId}-copy`}><Copy aria-hidden="true" data-icon="inline-start" />Copy command</Button>
      <span role="status" className="text-xs text-muted-foreground">{message}</span>
    </span>
  </div>;
}

// The installer's step (dns-help.ts): what to do, the command, and what to
// put in place of its capitalised words.
export function InstallerSteps({ step, testId, className = "" }: { step: InstallerStep; testId: string; className?: string }) {
  return <div className={`flex min-w-0 flex-col gap-1.5 ${className}`} data-testid={testId}>
    <p data-testid={`${testId}-after`}>{step.after}</p>
    <CommandLine command={step.command} testId={`${testId}-command`} />
    <p className="text-muted-foreground" data-testid={`${testId}-fill`}>{step.fill}</p>
  </div>;
}
