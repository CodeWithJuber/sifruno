import type { ReactNode } from "react";
import { CircleAlert, RefreshCw } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { RetryButton } from "@/components/retry-button";
import type { Retry } from "@/components/retry-button";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { t } from "@/lib/i18n";
import { brandWords } from "@/lib/product";
import { useLanguage } from "@/hooks/use-language";
import { useProductName } from "@/hooks/use-product-name";

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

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

export function ProblemAlert({ problem, retryLabel = msg("Try again"), testId, children, onRetry, retrying, onReload }: { problem: Problem; retryLabel?: string; testId: string; children?: ReactNode } & Way) {
  useLanguage();
  // Where a brand stands in for Sifruno, a sentence that names Sifruno names it.
  useProductName();
  return <Alert variant="destructive" role="alert" data-testid={testId}>
    <CircleAlert aria-hidden="true" />
    <AlertTitle>{brandWords(t(problem.what))}</AlertTitle>
    <AlertDescription className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-col gap-1">
        <div>{brandWords(problem.why)}</div>
        {problem.next && <div className="bidi-page"><span className="font-medium">{t("Next step:")}</span> <bdi>{brandWords(problem.next)}</bdi></div>}
      </div>
      {problem.technical && <Disclosure label={t("Technical details")} technical bodyClassName="bg-card">{problem.technical}</Disclosure>}
      {(onRetry || onReload || children) && <div className="flex flex-wrap gap-2">
        {onRetry && <RetryButton {...{ onRetry, retrying } as Retry}>{t(retryLabel)}</RetryButton>}
        {onReload && <Button variant="outline" size="sm" onClick={onReload}><RefreshCw aria-hidden="true" />{t(retryLabel)}</Button>}
        {children}
      </div>}
    </AlertDescription>
  </Alert>;
}
