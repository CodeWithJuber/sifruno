import { CircleAlert, RefreshCw } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";

// An error as the panel shows it: what happened (the title), why, what to do
// next, and the request under "Technical details", closed until asked for.
// The destructive alert colours the title and icon; the words carry the
// meaning, so the alert reads the same without colour.
export interface Problem { what: string; why: string; next: string; technical: string; status: number }

export function ProblemAlert({ problem, onRetry, testId }: { problem: Problem; onRetry?: () => void; testId: string }) {
  return <Alert variant="destructive" data-testid={testId}>
    <CircleAlert aria-hidden="true" />
    <AlertTitle>{problem.what}</AlertTitle>
    <AlertDescription className="flex flex-col gap-3">
      <div className="flex flex-col gap-1">
        <div>{problem.why}</div>
        <div><span className="font-medium">Next step:</span> {problem.next}</div>
      </div>
      {problem.technical && <details>
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
        <div className="mt-2 rounded-lg border border-border bg-card p-3 font-mono text-xs break-words whitespace-pre-wrap text-foreground">{problem.technical}</div>
      </details>}
      {onRetry && <Button variant="outline" size="sm" className="w-fit" onClick={onRetry}><RefreshCw aria-hidden="true" />Try again</Button>}
    </AlertDescription>
  </Alert>;
}
