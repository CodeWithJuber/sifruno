import { useEffect, useId, useRef, useState } from "react";
import { LoaderCircle, RefreshCw } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { StatusLight } from "@/components/ui/status-light";
import { checkingLabel, checkWordPressUpdates, newestCore, updatesSummary, whatFailed } from "@/lib/wordpress-updates-api";
import type { WordPressUpdate, WordPressUpdates } from "@/lib/wordpress-updates-api";
import type { WebsiteDetail } from "@/lib/websites-api";
import type { Problem } from "./state";
import { problemFrom, useHostName } from "./state";

// The Overview's "WordPress updates": on request, which parts of the
// website's WordPress have a newer version on wordpress.org. The check
// runs as the website's user and changes nothing, and it can take a
// minute, so it runs only when asked, one at a time; a check still on its
// way when the page goes is cancelled. Updating happens in WordPress admin.

const sectionClass = "rounded-lg border border-border bg-card flex flex-col gap-3 p-4 md:p-5";

export function WordPressUpdatesSection({ site }: { site: WebsiteDetail }) {
  const ids = useId();
  const hostName = useHostName();
  const [answer, setAnswer] = useState<WordPressUpdates>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState("");
  const running = useRef<AbortController | null>(null);
  useEffect(() => () => running.current?.abort(), []);
  // Another website on the same page: what was found was for the last one.
  useEffect(() => { running.current?.abort(); setAnswer(undefined); setProblem(undefined); setSaid(""); }, [site.account_id]);

  const run = async () => {
    if (running.current) return;
    const controller = new AbortController();
    running.current = controller;
    setBusy(true); setProblem(undefined); setSaid(checkingLabel);
    try {
      const found = await checkWordPressUpdates(site.account_id, { signal: controller.signal });
      setAnswer(found);
      setSaid(`${updatesSummary(found)}.`);
    } catch (error) {
      if (controller.signal.aborted) return;
      setProblem(problemFrom(error, whatFailed, false, hostName));
      setSaid("");
    } finally {
      if (running.current === controller) { running.current = null; setBusy(false); }
    }
  };

  const core = answer ? newestCore(answer) : undefined;
  const due = answer !== undefined && updatesSummary(answer) !== "Up to date";
  return <section className={sectionClass} aria-labelledby={`${ids}-heading`} aria-busy={busy} data-testid="wordpress-updates">
    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
      <div className="flex min-w-0 grow basis-64 flex-col gap-1">
        <h3 id={`${ids}-heading`}>WordPress updates</h3>
        <p className="text-sm text-muted-foreground">Asks wordpress.org whether a newer WordPress, plugin or theme is out. The check runs as this website's user and changes nothing.</p>
      </div>
      <Button variant="outline" size="sm" onClick={run} disabled={busy} data-testid="wordpress-updates-check">
        {busy ? <LoaderCircle className="animate-spin motion-reduce:animate-none" aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}
        {busy ? "Checking…" : answer ? "Check again" : "Check for updates"}
      </Button>
    </div>
    <p role="status" className={busy ? "text-sm text-foreground" : "sr-only"} data-testid="wordpress-updates-status">{said}</p>
    {/* The header's button checks again; the alert needs no second one. */}
    {problem && <ProblemAlert problem={problem} testId="wordpress-updates-problem" />}
    {answer && !problem && <div className="flex flex-col gap-3" data-testid="wordpress-updates-result" data-due={String(due)}>
      <StatusLight tone={due ? "warning" : "success"} label={`${updatesSummary(answer)} · WordPress ${answer.version}`} at={answer.checked_at} />
      {core && <UpdateList title="WordPress" items={[{ ...core, name: "WordPress" }]} testId="wordpress-updates-core" />}
      {answer.plugins.length > 0 && <UpdateList title="Plugins" items={answer.plugins} testId="wordpress-updates-plugins" />}
      {answer.themes.length > 0 && <UpdateList title="Themes" items={answer.themes} testId="wordpress-updates-themes" />}
      {due && <p className="text-sm text-foreground" data-testid="wordpress-updates-next">
        To update, open WordPress admin and go to Dashboard, then Updates. Take a backup first under Backups, so the website can go back if an update breaks it.
      </p>}
    </div>}
  </section>;
}

function UpdateList({ title, items, testId }: { title: string; items: WordPressUpdate[]; testId: string }) {
  const ids = useId();
  return <div className="flex flex-col gap-1">
    <h4 id={`${ids}-title`} className="text-sm font-medium text-foreground">{title}</h4>
    <ul aria-labelledby={`${ids}-title`} className="m-0 flex list-none flex-col divide-y divide-border p-0 text-sm" data-testid={testId}>
      {items.map((item) => <li key={item.name} className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-1.5" data-name={item.name}>
        <span className="min-w-0 wrap-anywhere text-foreground" translate="no">{item.name}</span>
        <span className="text-muted-foreground tabular-nums" dir="ltr">
          <bdi>{item.version}</bdi> <span aria-hidden="true">→</span><span className="sr-only"> to </span> <bdi className="font-medium text-foreground">{item.update_version}</bdi>
        </span>
      </li>)}
    </ul>
  </div>;
}
