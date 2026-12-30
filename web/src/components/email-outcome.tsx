import { CircleAlert, CircleCheck } from "lucide-react";
import { Disclosure } from "@/components/disclosure";

// What a send came to: the headline, why, what to do, and the mail server's
// reply under Technical details.
export function EmailOutcome({ result, headline, testId }: { result: { delivered: boolean; reason: string; technical: string; next?: string }; headline: string; testId: string }) {
  return <div role="status" className="flex min-w-0 items-start gap-2 text-sm" data-testid={testId} data-delivered={String(result.delivered)}>
    {result.delivered ? <CircleCheck className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" /> : <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />}
    <div className="flex min-w-0 flex-col gap-1">
      <span className="font-medium wrap-anywhere">{headline}</span>
      {result.reason && <span className="text-muted-foreground wrap-anywhere">{result.reason}</span>}
      {result.next && <span className="text-muted-foreground">{result.next}</span>}
      {result.technical && <Disclosure label="Technical details" technical bodyClassName="bg-card">{result.technical}</Disclosure>}
    </div>
  </div>;
}
