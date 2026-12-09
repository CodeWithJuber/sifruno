import { useState } from "react";
import type { ReactNode } from "react";
import { CircleAlert, LoaderCircle, RefreshCw } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";

// An error as the panel shows it: what happened (the title), why, what to do
// next, and the request under "Technical details", closed until asked for.
// The destructive alert colours the title and icon; the words carry the
// meaning, so the alert reads the same without colour. role="alert": a
// failure is announced at once. The technical text is not translated.
//
// onRetry adds an outline "Try again" button; retryLabel names it when the
// way back is something else ("Reload this website"). While a retry runs
// (onRetry returned a promise that has not settled, or retrying is true)
// the button shows a spinner and is disabled, but keeps focus. children are
// further actions (sm outline buttons or button-links, such as "Go to the
// home folder"), set in the same row after it.
export interface Problem { what: string; why: string; next: string; technical: string; status: number }

export function ProblemAlert({ problem, onRetry, retryLabel = "Try again", retrying = false, testId, children }: { problem: Problem; onRetry?: () => void | Promise<unknown>; retryLabel?: string; retrying?: boolean; testId: string; children?: ReactNode }) {
  const [pending, setPending] = useState(false);
  const busy = retrying || pending;
  const retry = () => {
    if (!onRetry || busy) return;
    const result = onRetry();
    if (result instanceof Promise) {
      setPending(true);
      void result.catch(() => undefined).finally(() => setPending(false));
    }
  };
  return <Alert variant="destructive" role="alert" data-testid={testId}>
    <CircleAlert aria-hidden="true" />
    <AlertTitle>{problem.what}</AlertTitle>
    <AlertDescription className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-col gap-1">
        <div>{problem.why}</div>
        {problem.next && <div><span className="font-medium">Next step:</span> {problem.next}</div>}
      </div>
      {problem.technical && <details>
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
        <div translate="no" className="mt-2 rounded-lg border border-border bg-card p-3 font-mono text-xs wrap-anywhere whitespace-pre-wrap text-foreground">{problem.technical}</div>
      </details>}
      {(onRetry || children) && <div className="flex flex-wrap gap-2">
        {onRetry && <Button variant="outline" size="sm" disabled={busy} focusableWhenDisabled onClick={retry}>
          {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}{retryLabel}
        </Button>}
        {children}
      </div>}
    </AlertDescription>
  </Alert>;
}
