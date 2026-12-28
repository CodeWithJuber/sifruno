import type { ReactNode } from "react";
import { CircleAlert, RefreshCw } from "lucide-react";
import { RetryButton } from "@/components/retry-button";
import type { Retry } from "@/components/retry-button";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";

// An error as the panel shows it: what happened (the title), why, what to do
// next, and the request under "Technical details", closed until asked for.
// The destructive alert colours the title and icon; the words carry the
// meaning, so the alert reads the same without colour. role="alert": a
// failure is announced at once. The technical text is not translated.
//
// onRetry adds an outline "Try again" button (RetryButton: it shows that it
// is trying, and it must be told until when); retryLabel names it when it
// says something else ("Check again"). Leave the alert on the page until the
// answer is in. onReload is for a button after which the alert goes at once
// and the page reads itself again ("Reload this website"): it has nothing to
// wait for here. children are further actions (sm outline buttons or
// button-links, such as "Go to the home folder"), set in the same row after
// it.
export interface Problem { what: string; why: string; next: string; technical: string; status: number }

type Way =
  | { onRetry?: () => Promise<unknown>; retrying?: boolean; onReload?: undefined }
  | { onRetry?: () => unknown; retrying: boolean; onReload?: undefined }
  | { onReload?: () => void; onRetry?: undefined; retrying?: undefined };

export function ProblemAlert({ problem, retryLabel = "Try again", testId, children, onRetry, retrying, onReload }: { problem: Problem; retryLabel?: string; testId: string; children?: ReactNode } & Way) {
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
      {(onRetry || onReload || children) && <div className="flex flex-wrap gap-2">
        {onRetry && <RetryButton {...{ onRetry, retrying } as Retry}>{retryLabel}</RetryButton>}
        {onReload && <Button variant="outline" size="sm" onClick={onReload}><RefreshCw aria-hidden="true" />{retryLabel}</Button>}
        {children}
      </div>}
    </AlertDescription>
  </Alert>;
}
