import { CircleAlert, CircleCheck } from "lucide-react";

// What a send came to: the headline, why, what to do, and the mail server's
// reply under Technical details.
export function EmailOutcome({ result, headline, testId }: { result: { delivered: boolean; reason: string; technical: string; next?: string }; headline: string; testId: string }) {
  return <div role="status" className="flex min-w-0 items-start gap-2 text-sm" data-testid={testId} data-delivered={String(result.delivered)}>
    {result.delivered ? <CircleCheck className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" /> : <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />}
    <div className="flex min-w-0 flex-col gap-1">
      <span className="font-medium wrap-anywhere">{headline}</span>
      {result.reason && <span className="text-muted-foreground wrap-anywhere">{result.reason}</span>}
      {result.next && <span className="text-muted-foreground">{result.next}</span>}
      {result.technical && <details>
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
        <div translate="no" dir="ltr" className="mt-2 rounded-lg border border-border bg-card p-3 font-mono text-xs wrap-anywhere whitespace-pre-wrap">{result.technical}</div>
      </details>}
    </div>
  </div>;
}
