import { useEffect, useRef, useState } from "react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Progress } from "@/components/ui/progress";
import { formatBytes, formatNumber } from "@/lib/format";
import { byReason, copyable, copyLabel, copyLine, doubledWords, folderReason, fromFile, getCopyReport, jobWords, lastFromFile, mailCopyFailed, messageDetails, openBoxes, readyBoxes, toBeCopied, trashWords, unfetchedWords } from "@/lib/mail-copy";
import type { CopyReport } from "@/lib/mail-copy";
import { allFinished, keyEnds } from "@/lib/mail-finish";
import { mailMoveProblem } from "@/lib/mail-move";
import type { MailMove, MailMoveLook, MovedMailbox } from "@/lib/mail-move";
import { problemBody } from "@/lib/move-page";
import { address } from "@/lib/website-email-api";
import { BusyButton } from "@/websites/busy-button";
import type { MailCopying } from "./mail-copy-state";

// "Copy the old mail": the mailboxes that were brought, how much of the mail
// each had on the old server is here, and the buttons that copy it and stop
// that. It is on the card in every state of the connection, since a copy
// goes on, waits and can be stopped without this page. Only starting one
// needs the connection. usable: the website is live. Once all of it is here
// the steps below go on (MailFinishPart.tsx), with a button of their own to
// copy what is new.

const Address = ({ name, domain }: { name: string; domain: string }) => <bdi translate="no" className="wrap-anywhere">{address(name, domain)}</bdi>;

// What of one mailbox stays on the old server, and which folders have
// another name here. A message has no sender or subject here: the server
// does not send them.
function ReportDialog({ accountId, domain, box, onClose }: { accountId: string; domain: string; box: MovedMailbox; onClose: () => void }) {
  const [report, setReport] = useState<CopyReport>();
  const [problem, setProblem] = useState<Problem>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setProblem(undefined);
    getCopyReport(accountId, box.name, { signal: controller.signal }).then(
      (next) => { if (!controller.signal.aborted) setReport(next); },
      (error: unknown) => { if (!controller.signal.aborted) setProblem(mailMoveProblem(error, mailCopyFailed.report)); });
    return () => controller.abort();
  }, [accountId, box.name, attempt]);
  const count = report?.not_copied.length ?? 0, unfetched = report?.unfetched ?? 0;
  const all = Math.max(box.copy?.not_copied ?? 0, count + unfetched), named = all - unfetched;
  return <Dialog open onOpenChange={(next) => { if (!next) onClose(); }}>
    <DialogContent className="max-h-[85dvh] grid-rows-[auto_minmax(0,1fr)_auto] sm:max-w-lg" showCloseButton={false} data-testid="mail-copy-report">
      <DialogHeader>
        <DialogTitle className="leading-snug wrap-anywhere">Old mail of <Address name={box.name} domain={domain} /></DialogTitle>
        <DialogDescription className="text-start">{all > 0 ? box.copy?.last_from_file ? "These messages are not here. Save what someone still needs from the old server before it is switched off, or keep the backup file." : "These messages stay on the old server. Save what someone still needs from there before that server is switched off." : "What the copy did differently from the old server."}</DialogDescription>
      </DialogHeader>
      <div className="flex min-h-0 flex-col gap-4 overflow-y-auto text-sm" tabIndex={0} role="group" aria-label="What was not copied">
        {problem ? <ProblemAlert problem={problem} onRetry={() => setAttempt((n) => n + 1)} testId="mail-copy-report-problem" />
          : !report ? <p role="status" className="flex items-center gap-2"><progress className="wizard-spinner" aria-hidden="true" />Loading the list…</p>
          : <>
            {named > count && <p data-testid="mail-copy-report-first">The first {formatNumber(count)} of {formatNumber(named)} are listed.</p>}
            {byReason(report.not_copied).map(({ why, next, messages }) => <div key={why} className="flex flex-col gap-1" data-testid="mail-copy-reason">
              <h3 className="font-medium">{why}</h3>
              {next && <p data-testid="mail-copy-reason-next"><span className="font-medium">Next step:</span> {next}</p>}
              <ul role="list" className="flex flex-col divide-y divide-border">{messages.map((m, i) => <li key={i} className="flex flex-wrap items-baseline justify-between gap-x-4 py-1.5">
                <bdi translate="no" className="min-w-0 wrap-anywhere">{m.folder}</bdi>
                <span className="text-muted-foreground tabular-nums">{messageDetails(m)}</span>
              </li>)}</ul>
            </div>)}
            {unfetched > 0 && <p data-testid="mail-copy-unfetched">{unfetchedWords(unfetched, box.copy?.last_from_file)}</p>}
            {report.folders.length > 0 && <div className="flex flex-col gap-1" data-testid="mail-copy-folders">
              <h3 className="font-medium">Folders whose mail is in another folder here</h3>
              <ul role="list" className="flex flex-col divide-y divide-border">{report.folders.map((f, i) => <li key={i} className="py-1.5 wrap-anywhere">The mail of <bdi translate="no" className="font-medium">{f.folder}</bdi> is in <bdi translate="no" className="font-medium">{f.here}</bdi>, because {folderReason(f.reason)}.</li>)}</ul>
            </div>}
            {all === 0 && report.folders.length === 0 && <p data-testid="mail-copy-report-none">Nothing was left out, and every folder has the name it had.</p>}
          </>}
      </div>
      <DialogFooter><DialogClose render={<Button type="button" variant="outline" />}>Close</DialogClose></DialogFooter>
    </DialogContent>
  </Dialog>;
}

export function MailCopyPart({ move, look, usable, copying }: { move: MailMove; look: MailMoveLook | undefined; usable: boolean; copying: MailCopying }) {
  const { on, busy, failure, stale, connection, first, held, names } = copying;
  const [detail, setDetail] = useState<string>();
  const [checked, setChecked] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const boxes = readyBoxes(move);
  if (boxes.length === 0 && !on) return null;

  const job = move.copy, free = new Set(copyable(move).map((m) => m.name));
  const open = openBoxes(move), rest = open.some(toBeCopied), ended = allFinished(move), ends = keyEnds(move), file = look ? look.file !== undefined : fromFile(move);
  const finished = !on && !rest && open.some((m) => m.copy?.state === "done"), begun = open.some((m) => m.copy);
  // While Stop is not confirmed its problem says what the copy does.
  const status = failure?.step === "stop" ? undefined : busy === "copy" && job?.waiting === "connection" ? { words: "The connection is open again. The copy goes on over it…", next: "", wait: "" as const } : job && jobWords(job, lastFromFile(move));
  const shown = boxes.find((m) => m.name === detail);
  const start = (list: string[]) => {
    setChecked(list.length === 0);
    if (list.length > 0) void copying.copy(list).then((ok) => { if (ok) heading.current?.focus(); });
  };
  // Those of a refused request that can still be copied.
  const again = failure?.names.filter((name) => boxes.some((m) => m.name === name)) ?? [];
  const retry = failure?.step === "stop" ? { onRetry: () => copying.stop() } : usable && connection && !held && again.length > 0 ? { onRetry: () => copying.copy(again) } : {};
  // While a copy is on, the button is there for what was ticked besides.
  const ticks = usable && connection !== undefined && free.size > 0 && rest, offers = ticks && (!on || names.length > 0);

  return <section aria-labelledby="email-copy-heading" className="flex flex-col gap-3 border-t border-border pt-4" data-testid="mail-copy" data-on={String(on)}>
    <h3 id="email-copy-heading" ref={heading} tabIndex={-1} className="font-medium outline-none">Copy the old mail</h3>
    {!on && !finished && open.length > 0 && <p className="text-sm" data-testid="mail-copy-lead">Sifruno adds the messages {file ? "in the backup file" : "the old server has"} to the mailboxes here, each in its folder.{!file && " On the old server nothing changes."} Copying again adds only what is not here yet.</p>}
    {status && (status.wait === "" ? <p className="flex items-center gap-2 text-sm" data-testid="mail-copy-status" data-waiting={job?.waiting}><progress className="wizard-spinner shrink-0" aria-hidden="true" />{status.words}</p>
      : <Alert variant={status.wait} data-testid="mail-copy-status" data-waiting={job?.waiting}><AlertDescription className="flex flex-col gap-1 text-foreground">
        <div>{status.words}</div>
        {status.next && <div><span className="font-medium">Next step:</span> {status.next}</div>}
      </AlertDescription></Alert>)}
    {finished && usable && <p className="text-sm" data-testid="mail-copy-finished">This copy is finished. Mail that arrived on the old server after {fromFile(move) ? "the backup was made" : "it"} is not here yet: the steps below say what comes next.</p>}
    {ended && <p className="text-sm" data-testid="mail-copy-ended">The move of {boxes.length === 1 ? "this mailbox" : "these mailboxes"} is finished. No more old mail can be copied into {boxes.length === 1 ? "it" : "them"}.</p>}
    {ends && <Alert variant="warning" data-testid="mail-copy-until"><AlertDescription className="text-foreground wrap-anywhere">{ends}</AlertDescription></Alert>}
    {(finished || ended || usable && free.size > 0 && !on) && <p className="text-sm" data-testid="mail-copy-trash">{finished || ended ? trashWords.after : trashWords.before}</p>}

    <ul role="list" className="flex flex-col divide-y divide-border rounded-lg border border-border" data-testid="mail-copy-boxes">{boxes.map((m) => {
      const line = copyLine(m, job, first), full = address(m.name, move.domain), size = look?.mailboxes.find((box) => box.name === m.name)?.used_bytes;
      return <li key={m.name} className="flex items-start gap-3 p-3 text-sm" data-testid="mail-copy-box" data-name={m.name} data-state={line.state}>
        {ticks && (free.has(m.name)
          ? <Checkbox className="mt-0.5" checked={names.includes(m.name)} disabled={Boolean(busy)} onCheckedChange={(to) => { setChecked(false); copying.tick(m.name, to); }} aria-label={`Copy the mail of ${full}`} data-testid="mail-copy-tick" />
          : <span className="mt-0.5 size-4 shrink-0" aria-hidden="true" />)}
        <div className="flex min-w-0 grow flex-col gap-1.5">
          <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
            <span className="font-medium"><Address name={m.name} domain={move.domain} /></span>
            {size !== undefined && <span className="text-xs text-muted-foreground tabular-nums">{formatBytes(size)} {look?.file ? "in the backup file" : "on the old server"}</span>}
          </div>
          {line.words && <p className={line.attention || line.state === "runs" ? "" : "text-muted-foreground"} data-testid="mail-copy-words">{line.words}</p>}
          {line.bar && <Progress value={line.bar.value} max={line.bar.max} aria-label={`Mail of ${full} copied`} />}
          {line.next && <p data-testid="mail-copy-next"><span className="font-medium">Next step:</span> {line.next}</p>}
          {m.copy && m.copy.doubled > 0 && <p className="text-muted-foreground" data-testid="mail-copy-doubled">{doubledWords(m.copy)}</p>}
          {m.copy && (m.copy.not_copied > 0 || line.state === "done" && m.copy.found > 0) && <div><Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" onClick={() => setDetail(m.name)} data-testid="mail-copy-details">{m.copy.not_copied > 0 ? "Show what was not copied" : "Details"}<span className="sr-only"> for {full}</span></Button></div>}
        </div>
      </li>;
    })}</ul>

    {stale && (stale.over ? <ProblemAlert problem={stale.problem} testId="mail-copy-stale" />
      : <p className="text-sm text-muted-foreground" data-testid="mail-copy-stale">The panel could not read just now how far the copy is, so these numbers may be old. The copy does not need this page, which goes on trying.</p>)}
    {failure && <ProblemAlert problem={{ ...failure.problem, why: problemBody(failure.problem.what, failure.problem.why) }} testId="mail-copy-problem" {...retry} />}
    {checked && names.length === 0 && <p role="alert" className="text-sm text-destructive" data-testid="mail-copy-tick-one">Tick at least one mailbox.</p>}
    {usable && !connection && !on && rest && <p className="text-sm" data-testid="mail-copy-connect">{begun ? "To copy again, connect" : "To copy the mail, connect"} {file ? "with a backup file or" : ""} to the old server first, further down. The button is here once it is connected.</p>}
    {(offers || on) && <div className="flex flex-wrap gap-2">
      {offers && <BusyButton type="button" variant={on ? "outline" : "default"} busy={busy === "copy"} busyLabel="Starting…" disabled={Boolean(busy) || held} onClick={() => start(names)} data-testid="mail-copy-start">{copyLabel(move, names)}</BusyButton>}
      {usable && connection && job?.waiting === "retry" && !job.stopping && <Button type="button" variant="outline" disabled={Boolean(busy) || held} onClick={() => start(job.mailboxes.filter((name) => boxes.some((m) => m.name === name)))} data-testid="mail-copy-now">Try now</Button>}
      {on && <BusyButton type="button" variant="outline" busy={busy === "stop" || Boolean(job?.stopping)} busyLabel="Stopping…" disabled={Boolean(busy)} onClick={() => void copying.stop().then((ok) => { if (ok) heading.current?.focus(); })} data-testid="mail-copy-stop">Stop</BusyButton>}
    </div>}
    {shown && <ReportDialog accountId={move.account_id} domain={move.domain} box={shown} onClose={() => setDetail(undefined)} />}
  </section>;
}
