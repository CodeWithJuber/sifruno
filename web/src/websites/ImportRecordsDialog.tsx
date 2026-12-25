import { Fragment, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { byReason, firstTicks, importGroups, importKey, importLines, importStateWords, mailWarning, oldZoneWords, recordCount, shortValue, zoneTextProblem } from "@/lib/dns-import";
import { dayLabel } from "@/lib/websites-api";
import { displayName, maxZoneFileBytes } from "@/lib/website-dns-api";
import type { DnsImportPreview, DnsImportRecord, DnsOldZone } from "@/lib/website-dns-api";
import { BusyButton } from "./busy-button";

// Importing the records a domain had at its old DNS host, in two steps: the
// zone file, pasted or chosen, and then what the server makes of it, one
// row for each record, ticked where taking it changes nothing that is there
// and needs no second look. Nothing is written before Import is pressed,
// and the server judges the file again then. For a website moved from
// cPanel the file can be the old server's own (moved, old): it is read and
// looked at right away, and Back shows its text.

export function ImportRecordsDialog({ open, moved, old, domain, preview, look, reading, writing, readProblem, writeProblem, onClose, onBack, onRead, onTake }: {
  open: boolean; moved: boolean; old?: DnsOldZone; domain: string; preview?: DnsImportPreview; look: number; reading: boolean; writing: boolean; readProblem?: Problem; writeProblem?: Problem;
  onClose: () => void; onBack: () => void; onRead: (text: string) => void; onTake: (records: DnsImportRecord[]) => void;
}) {
  const [text, setText] = useState("");
  const first = useRef<HTMLInputElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  useEffect(() => { if (!open) setText(""); }, [open]);
  useEffect(() => { if (old) setText(old.text); }, [old]);
  // The second step takes the place of the first, and another look at the
  // file the place of the last: the reader is told by the title, and starts
  // there; Back starts at the file. look is 0 while there is no preview.
  const step = preview !== undefined;
  const shown = useRef(look);
  useEffect(() => {
    if (shown.current !== look && open) (look ? title : first).current?.focus();
    shown.current = look;
  }, [look, open]);
  return <Dialog open={open} onOpenChange={(next) => { if (!next) onClose(); }}>
    <DialogContent className="grid-cols-1 sm:max-w-2xl" initialFocus={moved ? title : first} showCloseButton={!writing} data-testid="import-dialog" data-step={step ? "choose" : "file"}>
      <DialogHeader>
        <DialogTitle ref={title} tabIndex={-1} className="wrap-anywhere leading-snug outline-none">{step ? <>Choose the records for <bdi translate="no">{domain}</bdi></> : moved ? "Records from the old server" : "Import records"}</DialogTitle>
        <DialogDescription>{step
          ? "Nothing is written until you press Import. The website's own addresses stay on this server."
          : moved ? <>The move kept the zone file <bdi translate="no">{domain}</bdi> had on the old server. You see every record before anything changes.</>
          : <>Take over the records <bdi translate="no">{domain}</bdi> has at its old DNS host. Get its zone file there: cPanel, Cloudflare and most others can download one. You see every record before anything changes.</>}</DialogDescription>
        {old && text === old.text && <p className="text-sm text-foreground" data-testid="import-old">{oldZoneWords(dayLabel(old.read_at))}</p>}
      </DialogHeader>
      {preview
        ? <Choose key={look} preview={preview} busy={writing} problem={writeProblem ?? readProblem} onBack={onBack} onTake={onTake} onAgain={() => onRead(text)} again={reading} />
        : moved && !old && !readProblem ? <div aria-busy="true"><span className="sr-only">Reading the old server's records…</span><Skeleton className="h-40 w-full" /></div>
        : <FileForm text={text} setText={setText} first={first} busy={reading} problem={readProblem} onRead={onRead} />}
    </DialogContent>
  </Dialog>;
}

function FileForm({ text, setText, first, busy, problem, onRead }: { text: string; setText: (text: string) => void; first: React.RefObject<HTMLInputElement | null>; busy: boolean; problem?: Problem; onRead: (text: string) => void }) {
  const [error, setError] = useState<string>();
  const area = useRef<HTMLTextAreaElement>(null);
  const choose = (file?: File) => {
    if (!file) return;
    if (file.size > maxZoneFileBytes) { setError(zoneTextProblem("x".repeat(maxZoneFileBytes + 1), maxZoneFileBytes)); return; }
    void file.text().then((read) => { setText(read); setError(undefined); }, () => setError("This file could not be read. Open it in a text editor and paste its text instead."));
  };
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const wrong = zoneTextProblem(text, maxZoneFileBytes);
    setError(wrong);
    if (wrong) area.current?.focus(); else onRead(text);
  };
  return <form method="post" className="contents" onSubmit={submit} noValidate data-testid="import-form">
    <Field>
      <FieldLabel htmlFor="zone-file">Zone file</FieldLabel>
      <Input id="zone-file" ref={first} type="file" accept=".txt,.zone,.db,.bind,text/plain" disabled={busy} onChange={(e) => choose(e.target.files?.[0])} data-testid="zone-file" />
    </Field>
    <Field data-invalid={error ? true : undefined}>
      <FieldLabel htmlFor="zone-text">Or paste its text</FieldLabel>
      <Textarea id="zone-text" ref={area} value={text} rows={8} spellCheck={false} autoCapitalize="none" autoComplete="off" wrap="off" dir="ltr" className="field-sizing-fixed max-h-72 font-mono text-xs"
        aria-describedby="zone-text-hint" aria-invalid={error ? true : undefined} disabled={busy} onChange={(e) => setText(e.target.value)} data-testid="zone-text" />
      <FieldDescription id="zone-text-hint">One record on each line, such as <code translate="no" className="wrap-anywhere">shop 3600 IN CNAME shop.example.net.</code></FieldDescription>
      {error && <FieldError data-testid="zone-text-error">{error}</FieldError>}
    </Field>
    {problem && <ProblemAlert problem={problem} testId="import-read-problem" />}
    <DialogFooter>
      <DialogClose render={<Button type="button" variant="outline" />} data-testid="cancel-import">Cancel</DialogClose>
      <BusyButton type="submit" busy={busy} busyLabel="Reading…" data-testid="read-zone-file">Show the records</BusyButton>
    </DialogFooter>
  </form>;
}

function Choose({ preview, busy, problem, onBack, onTake, onAgain, again }: { preview: DnsImportPreview; busy: boolean; problem?: Problem; onBack: () => void; onTake: (records: DnsImportRecord[]) => void; onAgain: () => void; again: boolean }) {
  const [ticked, setTicked] = useState(() => firstTicks(preview.records));
  const groups = importGroups(preview.records);
  const chosen = [...groups.ready, ...groups.ask].filter((r) => ticked.has(importKey(r)));
  const warning = mailWarning(preview, ticked);
  const tick = (r: DnsImportRecord, on: boolean) => setTicked((before) => { const next = new Set(before); if (on) next.add(importKey(r)); else next.delete(importKey(r)); return next; });
  const reasons = useId();
  const rows = (records: DnsImportRecord[], reason?: string) => <ul role="list" className="flex min-w-0 flex-col divide-y divide-border rounded-lg border border-border">
    {records.map((r) => <Row key={importKey(r)} record={r} domain={preview.domain} reason={reason} ticked={ticked.has(importKey(r))} busy={busy} onTick={(on) => tick(r, on)} />)}
  </ul>;
  const canImport = groups.ready.length + groups.ask.length > 0;
  return <>
    {warning && <Alert role="status" data-testid="import-mail-warning"><TriangleAlert aria-hidden="true" /><AlertTitle>Mail for this domain</AlertTitle><AlertDescription>{warning}</AlertDescription></Alert>}
    {!canImport && <p className="text-foreground" data-testid="import-nothing">This file has no record to take over: each one is in the zone already or is left out. The reasons are below.</p>}
    {groups.ready.length > 0 && <section className="flex min-w-0 flex-col gap-2" aria-labelledby="import-ready"><h3 id="import-ready" className="text-sm font-medium">Ready to import</h3>{rows(groups.ready)}</section>}
    {groups.ask.length > 0 && <section className="flex min-w-0 flex-col gap-2" aria-labelledby="import-ask"><h3 id="import-ask" className="text-sm font-medium">Not ticked: read why first</h3>
      {byReason(groups.ask).map(({ note, records }, i) => records.length === 1 ? <Fragment key={note}>{rows(records)}</Fragment>
        : <Fragment key={note}><p id={`${reasons}-${i}`} className="wrap-anywhere text-muted-foreground not-first:mt-1" data-testid="import-reason">{note}</p>{rows(records, `${reasons}-${i}`)}</Fragment>)}
    </section>}
    {groups.leftOut.length > 0 && <Rest title={`Left out: ${recordCount(groups.leftOut.length)}, and why`} open={!canImport} testId="import-left-out" records={groups.leftOut} domain={preview.domain} />}
    {groups.same.length > 0 && <Rest title={`In the zone already: ${recordCount(groups.same.length)}`} open={groups.same.some((r) => r.note !== "")} testId="import-same" records={groups.same} domain={preview.domain} />}
    {preview.ttl_limited && <p className="text-muted-foreground" data-testid="import-ttl">Some records in the file have a time to live this server does not use. They get the nearest it does, from 60 to 86400 seconds.</p>}
    {problem && <ProblemAlert problem={problem} testId="import-problem" onRetry={onAgain} retryLabel="Look at the records again" retrying={again} />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onBack} data-testid="import-back">Back</Button>
      <BusyButton type="button" busy={busy} busyLabel="Importing…" disabled={chosen.length === 0 || again} onClick={() => onTake(chosen)} data-testid="confirm-import">{chosen.length === 0 ? "Import" : `Import ${recordCount(chosen.length)}`}</BusyButton>
    </DialogFooter>
  </>;
}

function Row({ record: r, domain, reason, ticked, busy, onTick }: { record: DnsImportRecord; domain: string; reason?: string; ticked: boolean; busy: boolean; onTick: (on: boolean) => void }) {
  const id = useId();
  const state = importStateWords(r);
  return <li className="flex min-w-0 items-start gap-3 p-3" data-testid="import-row" data-name={r.name} data-type={r.type} data-state={r.state}>
    <Checkbox id={id} checked={ticked} disabled={busy} className="mt-0.5" aria-describedby={reason ? `${id}-about ${reason}` : `${id}-about`} onCheckedChange={(on) => onTick(on)} data-testid="import-tick" />
    <div className="flex min-w-0 grow flex-col gap-1">
      <label htmlFor={id} className="flex min-w-0 cursor-pointer flex-wrap items-center gap-x-3 gap-y-1">
        <Badge variant="outline" className="font-mono">{r.type}</Badge>
        <bdi translate="no" className="min-w-0 wrap-anywhere text-foreground">{displayName(r.name, domain)}</bdi>
      </label>
      <div id={`${id}-about`} className="flex min-w-0 flex-col gap-1">
        {state && <span className="text-foreground">{state}</span>}
        <Values record={r} />
        {r.note && !reason && <p className="wrap-anywhere text-muted-foreground" data-testid="import-note">{r.note}</p>}
      </div>
    </div>
  </li>;
}

function Values({ record }: { record: DnsImportRecord }) {
  return <>{importLines(record).map((line) => <div key={line.label} className="flex min-w-0 flex-col">
    {line.label && <span className="text-xs text-muted-foreground">{line.label}</span>}
    {line.values.map((v) => <code key={v} translate="no" className="font-mono text-xs wrap-anywhere text-foreground"><bdi>{shortValue(v)}</bdi></code>)}
  </div>)}</>;
}

function Rest({ title, open, testId, records, domain }: { title: string; open?: boolean; testId: string; records: DnsImportRecord[]; domain: string }) {
  return <details open={open} data-testid={testId}>
    <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline pointer-coarse:py-3">{title}</summary>
    <ul role="list" className="mt-2 flex min-w-0 flex-col divide-y divide-border rounded-lg border border-border">
      {records.map((r, i) => <li key={i} className="flex min-w-0 flex-col gap-1 p-3" data-testid="import-rest" data-name={r.name} data-type={r.type}>
        <span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
          <Badge variant="outline" className="font-mono">{r.type}</Badge>
          <bdi translate="no" className="min-w-0 wrap-anywhere text-foreground">{r.outside ? r.name : displayName(r.name, domain)}</bdi>
        </span>
        <Values record={r} />
        {r.note && <p className="text-muted-foreground">{r.note}</p>}
      </li>)}
    </ul>
  </details>;
}
