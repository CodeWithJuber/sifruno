import { useEffect, useRef, useState } from "react";
import { CircleCheck, LoaderCircle } from "lucide-react";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { DialogFooter } from "@/components/ui/dialog";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { suggestionTitle } from "@/lib/aihelp-api";
import type { Suggestion } from "@/lib/aihelp-api";
import { ruleOf, savedSentence, savePhpSettings, whatFailed } from "@/lib/php-settings-api";
import { changePhpVersion } from "@/lib/websites-api";
import type { Website, WebsiteDetail } from "@/lib/websites-api";
import { useProblemFrom } from "@/websites/state";

// A change AI help suggested: the card under the answer, and the review it
// opens in the same dialog. Only "Change it" asks for anything, and it asks
// the website's own php-settings or php route with the revision the
// suggestion was checked against. The words are ours, not the model's.

// What the page behind the dialog learns of a change.
export interface Changes {
  onSaved: (revision: number) => void;
  onPhpChanged: (next: WebsiteDetail) => void;
}

export function SuggestionCards({ suggestions, onReview }: { suggestions: Suggestion[]; onReview: (s: Suggestion) => void }) {
  if (suggestions.length === 0) return null;
  return <ul className="flex flex-col gap-2" data-testid="explain-suggestions">
    {suggestions.map((s) => <li key={s.setting} className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-card p-3" data-testid="explain-suggestion">
      <div className="flex min-w-0 flex-col gap-1">
        <p className="m-0 text-sm font-medium text-foreground wrap-anywhere">{suggestionTitle(s)}</p>
        <p className="m-0 text-xs text-muted-foreground">Suggested by AI. It can be wrong.</p>
      </div>
      <Button variant="outline" size="sm" onClick={() => onReview(s)} data-testid="explain-review">Review change<span className="sr-only">: {s.setting}</span></Button>
    </li>)}
  </ul>;
}

function affects(s: Suggestion): string {
  if (s.setting === "php_version") return `All of this website's PHP runs on PHP ${s.to} instead. Code that works on one version can fail on another: if a page breaks, change it back under Settings. No other website changes.`;
  return `${ruleOf(s.setting).about} It applies to every page of this website. No other website changes.`;
}

export function ReviewChange({ suggestion: s, site, changes, onLeave, onDone }: {
  suggestion: Suggestion; site: Website; changes: Changes; onLeave: () => void; onDone: (said: string) => void;
}) {
  const problemFrom = useProblemFrom();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const live = useRef(true);
  useEffect(() => { live.current = true; heading.current?.focus(); return () => { live.current = false; }; }, []);

  const change = async () => {
    if (busy) return;
    setBusy(true); setProblem(undefined);
    try {
      let said: string;
      if (s.setting === "php_version") {
        const next = await changePhpVersion({ ...site, revision: s.revision }, s.to);
        changes.onPhpChanged(next);
        said = `${next.domain} now runs PHP ${next.php_version}.`;
      } else {
        const next = await savePhpSettings(site.account_id, s.settings, s.revision);
        changes.onSaved(next.revision);
        said = savedSentence(site.domain, next);
      }
      if (live.current) onDone(said);
    } catch (error) {
      if (!live.current) return;
      const failed = problemFrom(error, s.setting === "php_version" ? "The PHP version was not changed." : whatFailed.save);
      // The settings pages' next steps point at a form this dialog lacks.
      if (failed.status === 409) failed.next = "Close this, then press Explain these errors again for suggestions about the website as it is now.";
      if (failed.status === 422) failed.next = "Leave it as it is, or make the change yourself under the website's Settings.";
      setProblem(failed); setBusy(false);
    }
  };

  const row = "grid gap-1 sm:grid-cols-[9rem_1fr] sm:gap-3";
  const term = "text-muted-foreground";
  return <>
    <div className="flex min-w-0 flex-col gap-3" data-testid="explain-change">
      <h3 ref={heading} tabIndex={-1} className="text-sm font-medium outline-none">Change this setting?</h3>
      <dl className="m-0 flex flex-col gap-2 rounded-lg border border-border bg-card p-3 text-sm wrap-anywhere">
        <div className={row}><dt className={term}>Website</dt><dd className="m-0"><bdi>{site.domain}</bdi></dd></div>
        <div className={row}><dt className={term}>Setting</dt><dd className="m-0">{s.setting === "php_version" ? "PHP version" : <>{ruleOf(s.setting).label} (<bdi translate="no">{s.setting}</bdi>)</>}</dd></div>
        <div className={row}><dt className={term}>From</dt><dd className="m-0" data-testid="change-from"><bdi translate="no">{s.from}</bdi></dd></div>
        <div className={row}><dt className={term}>To</dt><dd className="m-0 font-medium" data-testid="change-to"><bdi translate="no">{s.to}</bdi></dd></div>
        <div className={row}><dt className={term}>What it affects</dt><dd className="m-0">{affects(s)}</dd></div>
      </dl>
      <p className="m-0 text-sm text-muted-foreground">AI suggested this change, and it can be wrong. Nothing changes until you press Change it.</p>
      {problem && <ProblemAlert problem={problem} testId="change-problem" />}
    </div>
    <DialogFooter>
      <Button variant="outline" onClick={onLeave} disabled={busy} data-testid="change-leave">Leave it as it is</Button>
      <Button onClick={() => void change()} disabled={busy || problem !== undefined} focusableWhenDisabled data-testid="change-apply">
        {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}{busy ? "Changing…" : "Change it"}
      </Button>
    </DialogFooter>
  </>;
}

export function Changed({ said, others }: { said: string; others: boolean }) {
  return <Alert role="status" data-testid="explain-changed">
    <CircleCheck aria-hidden="true" />
    <AlertDescription className="text-foreground">
      <p className="m-0 text-foreground wrap-anywhere">{said} Open the page that failed again.</p>
      {others && <p className="m-0 text-foreground">The website has changed, so the other suggestions are no longer offered. If the page still fails, press Explain these errors again.</p>}
    </AlertDescription>
  </Alert>;
}
