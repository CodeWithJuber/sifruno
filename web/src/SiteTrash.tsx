import { useCallback, useEffect, useRef, useState } from "react";
import { ArrowLeft, CircleAlert, RefreshCw, Trash2, Undo2 } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Disclosure } from "@/components/disclosure";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { RetryButton } from "@/components/retry-button";
import { emptyTrash, listTrash, modifiedLabel, purgeItem, putBack } from "@/lib/files-api";
import type { Trash, TrashItem } from "@/lib/files-api";
import { stopsTheRun } from "@/lib/files-select";
import type { FileRights } from "@/lib/files-select";
import { emptyQuestion, fromFolder, itemName, itemSize, leftSentence, purgeQuestion, trashDone, trashRules } from "@/lib/files-trash";
import type { TrashJob } from "@/lib/files-trash";
import { formatNumber } from "@/lib/format";
import { useProblemFrom } from "@/websites/state";
import type { Problem } from "@/websites/state";
import { Outcome } from "./WebsitesPage";

// A website's trash, inside its Files page: what was deleted, from where,
// when and its size; put back one or several, delete them for good, or empty
// it. Each item is one request, one after another. A suspended website's
// trash can be looked at, not changed.

interface Failure { id: string; name: string; problem: Problem }
type Ask = { kind: "purge"; items: TrashItem[] } | { kind: "empty" };

export function SiteTrash({ accountId, writable, rights, onBack }: { accountId: string; writable: boolean; rights: FileRights; onBack: () => void }) {
  const problemFrom = useProblemFrom();
  const [trash, setTrash] = useState<Trash>();
  const [problem, setProblem] = useState<Problem>();
  const [loading, setLoading] = useState(true);
  const [round, setRound] = useState(0);
  const [selected, setSelected] = useState<ReadonlySet<string>>(() => new Set());
  // What is being done: how many are done of how many.
  const [busy, setBusy] = useState<{ job: TrashJob | "empty"; done: number; total: number }>();
  const [notice, setNotice] = useState("");
  const [failures, setFailures] = useState<Failure[]>([]);
  const [ask, setAsk] = useState<Ask>();
  const [asking, setAsking] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const stop = useRef(false);
  const reload = useCallback(() => setRound((value) => value + 1), []);

  useEffect(() => { heading.current?.focus(); return () => { stop.current = true; }; }, []);
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    (async () => {
      try {
        const next = await listTrash(accountId, { signal: controller.signal });
        setTrash(next);
        setProblem(undefined);
        setSelected((now) => new Set(next.items.filter((item) => now.has(item.id)).map((item) => item.id)));
      } catch (error) {
        if (!controller.signal.aborted) setProblem(problemFrom(error, "The trash could not be opened."));
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    })();
    return () => controller.abort();
  }, [accountId, round, problemFrom]);

  const items = trash?.items ?? [];
  const chosen = items.filter((item) => selected.has(item.id));
  const mayRestore = writable && rights.putBack;
  const mayPurge = writable && rights.purge;
  const ticking = (mayRestore || mayPurge) && items.length > 0;

  const run = async (job: TrashJob, list: TrashItem[]) => {
    setAsking(false);
    setNotice("");
    setFailures([]);
    stop.current = false;
    const failed: Failure[] = [];
    let done = 0, left = 0;
    for (const item of list) {
      if (stop.current) break;
      setBusy({ job, done, total: list.length });
      try {
        if (job === "putBack") await putBack(accountId, item.id);
        else left += await purgeItem(accountId, item.id);
        done += 1;
      } catch (error) {
        const why = problemFrom(error, job === "putBack" ? "It was not put back." : "Nothing was deleted.");
        failed.push({ id: item.id, name: itemName(item), problem: why });
        if (stopsTheRun(why)) break;
      }
    }
    setBusy(undefined);
    setFailures(failed);
    setNotice([trashDone(job, done - left, list.length, list.length === 1 ? itemName(list[0]) : undefined, formatNumber), leftSentence(left, formatNumber)].filter(Boolean).join(" "));
    reload();
  };
  const empty = async () => {
    setAsking(false);
    setNotice("");
    setFailures([]);
    setBusy({ job: "empty", done: 0, total: 1 });
    try {
      const left = await emptyTrash(accountId);
      setNotice(leftSentence(left, formatNumber) || "The trash is empty.");
    } catch (error) {
      setFailures([{ id: "", name: "Trash", problem: problemFrom(error, "The trash was not emptied.") }]);
    }
    setBusy(undefined);
    reload();
  };
  const toggle = (id: string, on: boolean) => setSelected((now) => { const next = new Set(now); if (on) next.add(id); else next.delete(id); return next; });
  const askFor = (next: Ask) => { setAsk(next); setAsking(true); };
  const question = ask?.kind === "purge" ? purgeQuestion(ask.items, formatNumber) : ask ? emptyQuestion(items.length, trash?.skipped ?? 0, formatNumber) : undefined;

  return <section className="flex flex-col gap-4 rounded-lg border border-border bg-card p-4 md:p-6" aria-labelledby="files-trash-heading" data-testid="files-trash">
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="ghost" size="sm" onClick={onBack} data-testid="files-trash-back"><ArrowLeft aria-hidden="true" className="rtl:rotate-180" />Back to files</Button>
        <h2 id="files-trash-heading" ref={heading} tabIndex={-1} className="text-base font-medium text-foreground">Trash</h2>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {writable && rights.emptyTrash && trash && (items.length > 0 || trash.skipped > 0) && <Button variant="outline" size="sm" className="text-destructive" disabled={Boolean(busy)} onClick={() => askFor({ kind: "empty" })} data-testid="files-trash-empty"><Trash2 aria-hidden="true" />Empty trash…</Button>}
        <Button variant="ghost" size="icon-sm" onClick={reload} disabled={loading || Boolean(busy)} data-testid="files-trash-refresh"><RefreshCw aria-hidden="true" /><span className="sr-only">Refresh</span></Button>
      </div>
    </div>
    <p className="text-sm text-muted-foreground" data-testid="files-trash-rules">{trashRules(trash?.keep_days)}</p>

    <div role="status" className="flex flex-col gap-2 empty:hidden" data-testid="files-trash-status">
      {busy ? <div className="flex flex-wrap items-center gap-3 text-sm text-foreground">
        <span className="tabular-nums">{busy.job === "empty" ? "Emptying the trash…" : `${busy.job === "putBack" ? "Putting back" : "Deleting"} ${formatNumber(busy.done + 1)} of ${formatNumber(busy.total)}`}</span>
        {busy.total > 1 && <Button variant="outline" size="sm" onClick={() => { stop.current = true; }} data-testid="files-trash-stop">Stop</Button>}
      </div> : <Outcome text={notice} testId="files-trash-notice" />}
    </div>
    {failures.length > 0 && <ul role="list" aria-label="Not done" className="flex min-w-0 flex-col gap-2" data-testid="files-trash-failed">
      {failures.map((failure) => <li key={failure.id} className="flex min-w-0 flex-col gap-1 rounded-lg border border-destructive/40 p-3 text-sm">
        <span className="flex min-w-0 items-start gap-2 font-medium text-foreground"><CircleAlert className="size-4 shrink-0 translate-y-0.5 text-destructive" aria-hidden="true" /><span className="min-w-0 wrap-anywhere"><bdi translate="no">{failure.name}</bdi>: {failure.problem.what}</span></span>
        <span className="wrap-anywhere text-foreground">{failure.problem.why}</span>
        {failure.problem.next && <span className="wrap-anywhere"><span className="font-medium">Next step:</span> {failure.problem.next}</span>}
        {failure.problem.technical && <Disclosure label="Technical details" technical>{failure.problem.technical}</Disclosure>}
      </li>)}
    </ul>}

    {problem
      ? <ProblemAlert problem={problem} testId="files-trash-problem"><RetryButton onRetry={reload} retrying={loading} /></ProblemAlert>
      : !trash ? <div aria-busy="true" className="flex flex-col gap-2"><span className="sr-only">Loading the trash</span><Skeleton className="h-12 w-full" /><Skeleton className="h-12 w-full" /></div>
      : items.length === 0
        ? <Empty data-testid="files-trash-none"><EmptyHeader><EmptyTitle>{trash.skipped > 0 ? "Nothing in the trash can be put back" : "The trash is empty"}</EmptyTitle><EmptyDescription>What you delete in the file manager comes here.</EmptyDescription></EmptyHeader></Empty>
        : <>
          {ticking && <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <label className="flex items-center gap-2 text-sm pointer-coarse:min-h-11">
              <Checkbox checked={chosen.length === items.length} indeterminate={chosen.length > 0 && chosen.length < items.length} onCheckedChange={() => setSelected(chosen.length === items.length ? new Set() : new Set(items.map((item) => item.id)))} data-testid="files-trash-select-all" />
              Select all {formatNumber(items.length)}
            </label>
            {chosen.length > 0 && <div role="group" aria-label="Selected items" className="flex flex-wrap items-center gap-2" data-testid="files-trash-select-bar">
              <span className="text-sm font-medium tabular-nums">{formatNumber(chosen.length)} selected</span>
              {mayRestore && <Button variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => void run("putBack", chosen)} data-testid="files-trash-selected-put-back"><Undo2 aria-hidden="true" />Put back</Button>}
              {mayPurge && <Button variant="outline" size="sm" className="text-destructive" disabled={Boolean(busy)} onClick={() => askFor({ kind: "purge", items: chosen })} data-testid="files-trash-selected-purge">Delete for good…</Button>}
            </div>}
          </div>}
          <ul role="list" aria-label="In the trash" className="flex min-w-0 flex-col divide-y divide-border rounded-lg border border-border">
            {items.map((item) => <li key={item.id} className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 p-3" data-testid="trash-item" data-path={item.path}>
              {ticking && <Checkbox checked={selected.has(item.id)} onCheckedChange={(on) => toggle(item.id, on)} aria-label={`Select ${itemName(item)}`} data-testid="trash-select" />}
              <div className="flex min-w-0 grow basis-48 flex-col gap-0.5 text-sm">
                <bdi className="min-w-0 font-medium wrap-anywhere text-foreground" translate="no">{itemName(item)}</bdi>
                <span className="text-muted-foreground wrap-anywhere">Was in <bdi translate="no">{fromFolder(item)}</bdi></span>
                <span className="text-muted-foreground">Deleted {modifiedLabel(item.deleted)} · {itemSize(item)}</span>
              </div>
              {(mayRestore || mayPurge) && <div className="ms-auto flex flex-wrap items-center gap-2">
                {mayRestore && <Button variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => void run("putBack", [item])} data-testid="trash-put-back"><Undo2 aria-hidden="true" />Put back<span className="sr-only"> {itemName(item)}</span></Button>}
                {mayPurge && <Button variant="ghost" size="sm" className="text-destructive" disabled={Boolean(busy)} onClick={() => askFor({ kind: "purge", items: [item] })} data-testid="trash-purge">Delete for good<span className="sr-only">: {itemName(item)}</span></Button>}
              </div>}
            </li>)}
          </ul>
        </>}
    {trash && (trash.skipped > 0 || trash.truncated) && <div className="text-sm text-muted-foreground" data-testid="files-trash-unlisted">
      {trash.truncated && <div>The trash holds more than is listed here. Empty it to clear the rest.</div>}
      {trash.skipped > 0 && <div>{trash.skipped === 1 ? "1 thing" : `${formatNumber(trash.skipped)} things`} in the trash folder cannot be listed. Empty trash removes {trash.skipped === 1 ? "it" : "them"}.</div>}
    </div>}

    <Dialog open={asking} onOpenChange={setAsking}>
      <DialogContent className="sm:max-w-md" data-testid="files-trash-dialog">
        {question && <div className="flex min-w-0 flex-col gap-4">
          <DialogHeader>
            <DialogTitle className="wrap-anywhere">{question.title}</DialogTitle>
            <DialogDescription>{question.body}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setAsking(false)} autoFocus>Cancel</Button>
            <Button type="button" variant="destructive" onClick={() => { if (ask?.kind === "purge") void run("purge", ask.items); else void empty(); }} data-testid="files-trash-confirm"><Trash2 aria-hidden="true" />{question.confirm}</Button>
          </DialogFooter>
        </div>}
      </DialogContent>
    </Dialog>
  </section>;
}
