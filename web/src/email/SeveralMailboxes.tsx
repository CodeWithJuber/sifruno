import { useEffect, useId, useRef, useState } from "react";
import type { ChangeEvent, FormEvent } from "react";
import { Check, CircleCheck, Copy, Download, FileUp, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Textarea } from "@/components/ui/textarea";
import { useLeaveGuard } from "@/lib/leave-guard";
import { countListed, linesLeft, listProblem, madeText, mailboxesCount, maxListBytes, notAList, passwordsFile, passwordsFileName, readMailboxList } from "@/lib/several-mailboxes";
import type { ListProblem } from "@/lib/several-mailboxes";
import { address, checkSize, createMailbox, givenMb, mayHaveChanged, sizeFields, startingMb } from "@/lib/website-email-api";
import type { WebsiteEmail } from "@/lib/website-email-api";
import { useShell } from "@/shell/context";
import { usePlanMost } from "@/websites/plan-tools";
import { useProblemFrom } from "@/websites/state";
import { SizeField, sizeOf } from "./parts";

// Several mailboxes at once, from a list typed, pasted or opened from a CSV
// file. They are made one after another, each by the request of New mailbox,
// and the run stops at the first that fails: what is left stays in the box.
// A password the panel made is shown until the person says it is saved, since
// nobody can read it again.

const shownProblems = 8;

export function SeveralMailboxesDialog({ email, onMade, onFailed, onClose }: { email: WebsiteEmail; onMade: (next: WebsiteEmail) => void; onFailed: () => void; onClose: () => void }) {
  const ids = useId();
  const { viewer } = useShell();
  const most = usePlanMost("max_mailboxes");
  const problemOf = useProblemFrom();
  const [text, setText] = useState("");
  const [size, setSize] = useState(() => sizeFields(startingMb(email)));
  const [sizeError, setSizeError] = useState<string>();
  const [wrong, setWrong] = useState<{ whole?: string; lines: ListProblem[] }>({ lines: [] });
  const [at, setAt] = useState<{ name: string; now: number; of: number }>();
  const [stopping, setStopping] = useState(false);
  const [result, setResult] = useState<{ text: string; all: boolean; problem?: Problem }>();
  const [made, setMade] = useState<ReadonlyMap<string, { password: string; unsure: boolean }>>(() => new Map());
  const stop = useRef(false);
  const picker = useRef<HTMLInputElement>(null);
  const outcome = useRef<HTMLDivElement>(null);
  useEffect(() => { stop.current = false; return () => { stop.current = true; }; }, []);
  useEffect(() => { if (result) outcome.current?.focus(); }, [result]);
  const running = at !== undefined, unsaved = made.size > 0, done = result?.all === true;
  useLeaveGuard(running || unsaved, running ? "Leave this page? The mailbox being made now is still made. The ones after it are not, and passwords the panel made are not shown again."
    : "Leave this page? The passwords the panel made are not shown again.");

  const change = (next: string) => { setText(next); setWrong({ lines: [] }); };
  const openFile = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    // The same file can be chosen again after it was corrected.
    event.target.value = "";
    if (!file) return;
    const read = file.size > maxListBytes ? undefined : await file.text().catch(() => undefined);
    const problem = notAList(read);
    if (problem || read === undefined) setWrong({ whole: problem, lines: [] });
    else change(read);
  };

  const run = async () => {
    const each = checkSize(size.value, size.unit);
    setSizeError("problem" in each ? each.problem : undefined);
    const list = "problem" in each ? undefined : readMailboxList(text, email, each.mb);
    const whole = !list || list.problems.length ? undefined : list.mailboxes.length === 0 ? "Enter at least one name." : listProblem(list.mailboxes, email, sizeOf, most, viewer.restricted);
    setWrong({ whole, lines: list?.problems ?? [] });
    if (!list || whole || list.problems.length) return;
    stop.current = false;
    setStopping(false); setResult(undefined);
    const lines = new Set<number>();
    let now = email, problem: Problem | undefined;
    for (const [i, m] of list.mailboxes.entries()) {
      if (stop.current) break;
      setAt({ name: m.name, now: i + 1, of: list.mailboxes.length });
      const keep = (unsure: boolean) => { if (m.generated) setMade((all) => new Map(all).set(m.name, { password: m.password, unsure })); };
      try {
        now = await createMailbox(now, m.name, m.password, m.mb);
        lines.add(m.line); keep(false); onMade(now);
      } catch (error) {
        if (mayHaveChanged(error)) keep(true);
        const why = problemOf(error, "The mailbox was not made.");
        problem = { ...why, what: `${address(m.name, email.domain)}: ${why.what}` };
        onFailed();
        break;
      }
    }
    setAt(undefined);
    setText(linesLeft(text, lines));
    setResult({ text: madeText(lines.size, list.mailboxes.length), all: lines.size === list.mailboxes.length, problem });
  };

  const count = countListed(text);
  const left = Math.max(0, email.allowance_mb - givenMb(email.mailboxes));
  const errors = wrong.whole || wrong.lines.length > 0;
  return <Dialog open onOpenChange={(next) => { if (!next && !running && !unsaved) onClose(); }}>
    <DialogContent className="sm:max-w-lg" showCloseButton={false} data-testid="several-mailboxes-dialog" data-state-of-run={running ? "running" : done ? "done" : "asking"}>
      <form method="post" className="contents" noValidate onSubmit={(event: FormEvent) => { event.preventDefault(); if (!running && !done) void run(); }}>
        <DialogHeader>
          <DialogTitle className="leading-snug">Make several mailboxes</DialogTitle>
          <DialogDescription className="wrap-anywhere">Addresses of <bdi translate="no">{email.domain}</bdi>, made one after another.</DialogDescription>
        </DialogHeader>

        <div ref={outcome} tabIndex={-1} role="status" className="flex flex-col gap-3 outline-none empty:sr-only" data-testid="several-mailboxes-result">
          {running ? <p className="text-sm wrap-anywhere">Making {at.now} of {at.of}: <bdi translate="no">{address(at.name, email.domain)}</bdi>{stopping && ". Stopping after this one…"}</p>
            : result && <Alert variant={result.all ? "success" : "warning"} role={undefined}>{result.all ? <CircleCheck aria-hidden="true" /> : <TriangleAlert aria-hidden="true" />}<AlertTitle>{result.text}</AlertTitle></Alert>}
        </div>
        {!running && result?.problem && <ProblemAlert problem={result.problem} testId="several-mailboxes-failed" />}
        {!running && unsaved && <MadePasswords email={email} made={made} />}

        {!running && !done && <>
          <Field data-invalid={errors ? true : undefined}>
            <FieldLabel htmlFor={`${ids}-list`}>{result ? "Still to be made" : "Mailboxes, one a line"}</FieldLabel>
            <Textarea id={`${ids}-list`} dir="ltr" value={text} rows={7} spellCheck={false} autoCapitalize="none" autoComplete="off" wrap="off" className="max-h-[40dvh] font-mono text-sm" placeholder={"info\nsales"}
              aria-describedby={errors ? `${ids}-hint ${ids}-error` : `${ids}-hint`} aria-invalid={errors ? true : undefined} onChange={(event) => change(event.target.value)} data-testid="several-mailboxes-list" />
            <FieldDescription id={`${ids}-hint`}>A name is enough. To choose more, write <code translate="no">name, password, size in MB</code>, as in a CSV file. Without a password, the panel makes one.</FieldDescription>
            <div>
              <input ref={picker} type="file" accept=".csv,.txt,text/csv,text/plain" className="sr-only" tabIndex={-1} aria-hidden="true" onChange={(event) => void openFile(event)} data-testid="several-mailboxes-file" />
              <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" onClick={() => picker.current?.click()} data-testid="several-mailboxes-open-file"><FileUp aria-hidden="true" />Open a CSV file</Button>
            </div>
            {errors && <FieldError id={`${ids}-error`} data-testid="several-mailboxes-error">
              {wrong.whole ?? <ul role="list" className="flex flex-col gap-1">
                {wrong.lines.slice(0, shownProblems).map((p) => <li key={p.line} className="wrap-anywhere">Line {p.line}: {p.text}</li>)}
                {wrong.lines.length > shownProblems && <li>And {wrong.lines.length - shownProblems} more.</li>}
              </ul>}
            </FieldError>}
          </Field>
          <SizeField id="several-mailboxes-size" label="Size of each" value={size.value} unit={size.unit} onChange={(value, unit) => setSize({ value, unit })}
            hint={`For lines without a size. ${sizeOf(left)} of the website's ${sizeOf(email.allowance_mb)} is left.`} error={sizeError} />
        </>}

        <DialogFooter>
          {running ? <Button type="button" variant="outline" disabled={stopping} focusableWhenDisabled onClick={() => { stop.current = true; setStopping(true); }} data-testid="several-mailboxes-stop">{stopping ? "Stopping after this one…" : "Stop"}</Button>
            : <>
              <Button type="button" variant={done ? "default" : "outline"} onClick={onClose} data-testid="several-mailboxes-close">{unsaved ? "I have saved the passwords" : done ? "Close" : "Cancel"}</Button>
              {!done && <Button type="submit" data-testid="several-mailboxes-confirm">{count ? `Make ${mailboxesCount(count)}` : "Make mailboxes"}</Button>}
            </>}
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

function MadePasswords({ email, made }: { email: WebsiteEmail; made: ReadonlyMap<string, { password: string; unsure: boolean }> }) {
  const [copied, setCopied] = useState<"" | "copied" | "failed">("");
  const ids = useId();
  // One the panel lost sight of was made after all when the website has it.
  const rows = [...made].map(([name, { password, unsure }]) => ({ name, password, unsure: unsure && !email.mailboxes.some((m) => m.name === name) }));
  const file = () => passwordsFile(rows, email.domain);
  const copy = async () => { try { await navigator.clipboard.writeText(file()); setCopied("copied"); } catch { setCopied("failed"); } };
  const save = () => {
    const url = URL.createObjectURL(new Blob([file()], { type: "text/plain;charset=utf-8" }));
    const link = document.createElement("a");
    link.href = url; link.download = passwordsFileName(email.domain); link.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  };
  return <section aria-labelledby={`${ids}-title`} className="flex min-w-0 flex-col gap-2 rounded-lg border border-border p-3" data-testid="several-mailboxes-passwords">
    <h3 id={`${ids}-title`} className="text-sm font-medium">Save these passwords now</h3>
    <p className="text-sm text-muted-foreground">The panel made them and does not show them again.</p>
    <ul role="list" tabIndex={0} aria-label="Addresses and passwords" className="flex max-h-[30dvh] min-w-0 flex-col divide-y divide-border overflow-y-auto border-y border-border text-sm">
      {rows.map((row) => <li key={row.name} className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-4 py-2" data-testid="several-mailboxes-password" data-name={row.name}>
        <span className="min-w-0 wrap-anywhere"><bdi translate="no">{address(row.name, email.domain)}</bdi>{row.unsure && <span className="text-muted-foreground"> (may not have been made)</span>}</span>
        <code className="min-w-0 font-mono wrap-anywhere" dir="ltr" translate="no">{row.password}</code>
      </li>)}
    </ul>
    <div className="flex flex-wrap items-center gap-2">
      <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" onClick={save} data-testid="several-mailboxes-download"><Download aria-hidden="true" />Download as a text file</Button>
      <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" onClick={() => void copy()} data-testid="several-mailboxes-copy">{copied === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}Copy all</Button>
      <span role="status" className="text-sm text-muted-foreground">{copied === "copied" ? "Copied." : copied === "failed" ? "The browser did not allow copying. Download them instead." : ""}</span>
    </div>
  </section>;
}
