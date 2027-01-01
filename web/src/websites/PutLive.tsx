import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent, RefObject } from "react";
import { Link } from "@tanstack/react-router";
import { Check, Circle, CircleAlert, CircleCheck, LoaderCircle, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { linkButton } from "@/WebsitesPage";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Disclosure } from "@/components/disclosure";
import { Field, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { dateLabel } from "@/lib/api";
import { putLiveRoute, readPutLiveRoute } from "@/lib/auth-api";
import { afterNotes, backupAnchor, cannotGoLive, concerns, copiesToPutLive, liveSteps, liveWebsite, liveWhats, lostWith, noStorageTitle, noStorageWhy, putButton, resultTechnical, resultTitle, showsResult, visitorsNow, wayBack, whatHappens } from "@/lib/put-live";
import type { Named } from "@/lib/put-live";
import { checkConfirmDomain, getPutLive, pollIntervalMs, startPutLive } from "@/lib/site-backups-api";
import type { LiveJob, LiveResult, LiveWhat, PutLive } from "@/lib/site-backups-api";
import { getWebsite } from "@/lib/websites-api";
import type { WebsiteDetail } from "@/lib/websites-api";
import { onlyYourHostCan, serverWordsForCustomer } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { BusyButton } from "./busy-button";
import { usePlanToolsOff } from "./plan-tools";
import { useAnnouncer, useChange, useHostName, useRead } from "./state";

// "Put this copy live" (lib/put-live.ts), on a test copy's page and on its live
// website's. The job runs on the server; the page reads it again every few
// seconds and shows how it ended, with the backup that leads back.

const link = "text-primary underline-offset-4 hover:underline pointer-coarse:inline-flex pointer-coarse:min-h-11 pointer-coarse:items-center";

// What the live website of the page says of it. onEnded: a job ended, so the
// website may be another one than the page shows.
export function usePutLive(site: WebsiteDetail, enabled: boolean, onEnded: () => void) {
  const { viewer } = useShell();
  const live = liveWebsite(site);
  const on = enabled && viewer.can(readPutLiveRoute);
  const read = useRead<PutLive>(undefined, (signal) => getPutLive(live.account_id, { signal }), "How putting a test copy live goes could not be read.", on);
  const { text: announcement, announcer } = useAnnouncer();
  const data = read.data, running = Boolean(data?.running);
  const wasRunning = useRef(false);
  const ended = useRef(onEnded);
  ended.current = onEnded;
  const { loading, problem, retry } = read;
  useEffect(() => {
    if (running) {
      wasRunning.current = true;
      if (loading) return;
      // A panel that restarts does not answer for a while; the job goes on.
      const timer = window.setTimeout(() => void retry(), pollIntervalMs);
      return () => window.clearTimeout(timer);
    }
    if (!wasRunning.current || !data) return;
    wasRunning.current = false;
    announcer.say("status", data.last ? `${resultTitle(data.last, live.domain)}.` : "The job has finished.");
    ended.current();
  }, [data, running, loading, problem, retry, announcer, live.domain]);
  const last = data?.last && concerns(data.last, site) && showsResult(data.last) ? data.last : undefined;
  return { on, live, data, problem: read.problem, retry, replace: read.replace, running: data?.running ?? undefined, last, announcement, announcer };
}
export type PutLiveState = ReturnType<typeof usePutLive>;

// The button, for one copy. Its words are the same on both pages; who reads the
// page aloud hears which copy. Not while the live website is closed: the result
// beside it says what opens it.
export function PutLiveButton({ copy, state, onOpen }: { copy: Named; state: PutLiveState; onOpen: (copy: Named) => void }) {
  return <Button variant="outline" size="sm" disabled={!state.data || Boolean(state.running) || state.data.last?.website === "closed"} focusableWhenDisabled onClick={() => onOpen(copy)} data-testid="put-live-open">
    Put this copy live<span className="sr-only">: <bdi translate="no">{copy.domain}</bdi></span>
  </Button>;
}

// Whether this login may put the page's copies live, and why not where the page
// can say so.
export function usePutLiveRight(site: WebsiteDetail): { copies: Named[]; why: string } {
  const { viewer } = useShell();
  const hostName = useHostName();
  const noBackups = usePlanToolsOff().includes("backups");
  const gone = cannotGoLive(site);
  const copies = copiesToPutLive(site);
  if (gone) return { copies: [], why: gone };
  if (!viewer.can(putLiveRoute)) return { copies: [], why: "" };
  if (noBackups && copies.length) return { copies: [], why: `This website's plan does not include backups, and a copy goes live only after one. ${onlyYourHostCan("put a test copy live", hostName)}` };
  return { copies, why: "" };
}

// What is under the section's words: the job that runs, or how the last ended.
export function PutLiveStatus({ state }: { state: PutLiveState }) {
  const shown = Boolean(state.running || state.last);
  return <>
    <span role="status" className="sr-only" data-testid="put-live-said">{state.announcement}</span>
    {state.running ? <Running job={state.running} live={state.live.domain} /> : state.last && <Result last={state.last} live={state.live} />}
    {state.problem && !state.running && !shown && <ProblemAlert problem={state.problem} onRetry={state.retry} testId="put-live-problem" />}
  </>;
}

function Running({ job, live }: { job: LiveJob; live: string }) {
  const ids = useId();
  const steps = liveSteps(job, live);
  return <div className="flex flex-col gap-3 rounded-lg border border-border p-4" role="group" aria-labelledby={`${ids}-title`} data-testid="put-live-running" data-phase={job.phase}>
    <div className="flex flex-col gap-1">
      <h4 id={`${ids}-title`} className="text-sm font-medium wrap-anywhere">{job.phase === "restoring" ? <>Putting <bdi translate="no">{live}</bdi> back</> : <>Putting {job.copy_domain ? <bdi translate="no">{job.copy_domain}</bdi> : "the test copy"} live</>}</h4>
      <p className="text-sm text-muted-foreground wrap-anywhere">{visitorsNow(job.phase, live)} Started {dateLabel(job.started_at)}. You can leave this page; it goes on.</p>
    </div>
    <ol className="m-0 flex list-none flex-col gap-2 p-0 text-sm">
      {steps.map((step) => <li key={step.id} className={`flex items-start gap-2 wrap-anywhere ${step.state === "later" ? "text-muted-foreground" : "text-foreground"}`} aria-current={step.state === "now" ? "step" : undefined} data-testid="put-live-step" data-state={step.state}>
        {step.state === "done" ? <Check className="mt-0.5 size-4 shrink-0 text-success" aria-hidden="true" />
          : step.state === "now" ? <LoaderCircle className="mt-0.5 size-4 shrink-0 animate-spin motion-reduce:animate-none" aria-hidden="true" />
            : step.state === "failed" ? <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />
              : <Circle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />}
        <span>{step.text}{step.state !== "now" && <span className={step.state === "failed" ? "" : "sr-only"}>{step.state === "done" ? " (done)" : step.state === "failed" ? " (stopped)" : " (still to come)"}</span>}</span>
      </li>)}
    </ol>
  </div>;
}

function Result({ last, live }: { last: LiveResult; live: Named }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const noBackups = usePlanToolsOff().includes("backups");
  const words = (text: string) => viewer.restricted ? serverWordsForCustomer(text, hostName) : text;
  const filled = last.website === "live", ok = filled && last.status === "succeeded", closed = last.website === "closed";
  const technical = resultTechnical(last);
  // The backup is the way back from a live copy and the way out of a closed
  // website. After the others the website is as it was.
  const back = (filled || closed) && last.snapshot;
  return <Alert role="group" variant={ok ? "success" : "destructive"} data-testid="put-live-result" data-website={last.website}>
    {ok ? <CircleCheck aria-hidden="true" /> : <CircleAlert aria-hidden="true" />}
    <AlertTitle className="wrap-anywhere">{resultTitle(last, live.domain)}</AlertTitle>
    <AlertDescription className="flex min-w-0 flex-col gap-3 wrap-anywhere">
      <div className="flex flex-col gap-1">
        <div data-testid="put-live-message">{words(last.message)}</div>
        {last.next && <div data-testid="put-live-next"><span className="font-medium">Next step:</span> {words(last.next)}</div>}
        {afterNotes(last, live.domain).map((note) => <div key={note} data-testid="put-live-note">{note}</div>)}
        <div className="text-xs">Ended {dateLabel(last.finished_at)}.</div>
      </div>
      {ok && back && <div data-testid="put-live-back">{wayBack(live.domain)}</div>}
      {back && (noBackups ? <div>{onlyYourHostCan("restore that backup", hostName)}</div> : <div>
        <Link to="/websites/sites/$accountId/backups" params={{ accountId: live.account_id }} hash={backupAnchor(back)} className={linkButton("outline", "", "sm")} data-testid="put-live-open-backup">Open that backup</Link>
      </div>)}
      {technical && <Disclosure label="Technical details" technical bodyClassName="bg-card">{technical}</Disclosure>}
    </AlertDescription>
  </Alert>;
}

// The dialog, for the copy that is open in it. site is the page's own website;
// the other one of the pair is read when the dialog opens, because both must be
// as they are now.
export function PutLiveDialog({ site, copy, state, onClose }: { site: WebsiteDetail; copy?: Named; state: PutLiveState; onClose: () => void }) {
  const [busy, setBusy] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const close = () => { if (!busy) onClose(); };
  return <Dialog open={copy !== undefined} onOpenChange={(open) => { if (!open) close(); }}>
    <DialogContent showCloseButton={false} className="sm:max-w-xl" data-testid="put-live-dialog">
      {copy && (state.data?.configured === false
        ? <NoStorage copy={copy} live={state.live} />
        : <PutLiveForm site={site} copy={copy} state={state} field={field} busy={busy} setBusy={setBusy} onClose={onClose} />)}
    </DialogContent>
  </Dialog>;
}

function Title({ copy }: { copy: Named }) {
  return <DialogTitle className="leading-snug wrap-anywhere">Put <bdi translate="no">{copy.domain}</bdi> live</DialogTitle>;
}

function NoStorage({ copy, live }: { copy: Named; live: Named }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const setsUp = viewer.can("POST /api/v1/websites/backup-storage");
  return <>
    <DialogHeader>
      <Title copy={copy} />
      <DialogDescription className="text-start wrap-anywhere">This cannot start yet. Nothing was changed on <bdi translate="no">{live.domain}</bdi>.</DialogDescription>
    </DialogHeader>
    <Alert variant="warning" data-testid="put-live-no-storage">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>{noStorageTitle}</AlertTitle>
      <AlertDescription>{noStorageWhy} {setsUp ? "Set it up, then come back here." : onlyYourHostCan("set up backup storage", hostName)}</AlertDescription>
    </Alert>
    <DialogFooter>
      <DialogClose render={<Button type="button" variant="outline" />} data-testid="put-live-cancel">Close</DialogClose>
      {setsUp && <Link to="/server/backups" className={linkButton("default")} data-testid="put-live-set-up-storage">Set up backup storage</Link>}
    </DialogFooter>
  </>;
}

function PutLiveForm({ site, copy, state, field, busy, setBusy, onClose }: { site: WebsiteDetail; copy: Named; state: PutLiveState; field: RefObject<HTMLInputElement | null>; busy: boolean; setBusy: (busy: boolean) => void; onClose: () => void }) {
  const ids = useId();
  const live = state.live;
  const onCopy = copy.account_id === site.account_id;
  const otherId = onCopy ? live.account_id : copy.account_id;
  const other = useRead<WebsiteDetail>(undefined, (signal) => getWebsite(otherId, { signal }), `The website ${onCopy ? live.domain : copy.domain} could not be loaded.`);
  const change = useChange<"start">();
  const [what, setWhat] = useState<LiveWhat>("both");
  const [typed, setTyped] = useState("");
  const [error, setError] = useState<string>();
  const copied = onCopy ? site : other.data;
  const target = onCopy ? other.data : site;

  // The submit stays enabled: a wrong or empty domain shows its error at the
  // field, which takes focus.
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || !copied || !target) return;
    const mismatch = checkConfirmDomain(live.domain, typed);
    if (mismatch) { setError(mismatch); field.current?.focus(); return; }
    setBusy(true);
    const started = await change.run("start", "The test copy was not put live.", () => startPutLive(target, copied, what, typed), (running) => {
      state.replace({ configured: true, running, last: state.data?.last ?? null });
      state.announcer.say("status", `${copy.domain} is being put live.`);
      return "";
    });
    setBusy(false);
    if (started) onClose();
  };
  const when = copied ? dateLabel(copied.created_at) : "";
  const lost = copied && lostWith(what, live.domain, when);
  const failed = change.failed("start");

  return <form className="contents" method="post" noValidate onSubmit={(event) => void submit(event)} data-testid="put-live-form">
    <DialogHeader>
      <Title copy={copy} />
      <DialogDescription className="text-start wrap-anywhere">
        <bdi translate="no">{live.domain}</bdi>, the live website, is filled from <bdi translate="no">{copy.domain}</bdi>{copied && <>, a copy made <time dateTime={copied.created_at} data-testid="put-live-copied-at">{when}</time></>}. The copy itself is not changed.
      </DialogDescription>
    </DialogHeader>
    {other.problem && !other.data && <ProblemAlert problem={other.problem} onRetry={other.retry} testId="put-live-read-problem" />}
    {!other.data && !other.problem && <p role="status" className="flex items-center gap-2 text-sm text-muted-foreground"><LoaderCircle className="size-4 animate-spin motion-reduce:animate-none" aria-hidden="true" />Reading both websites…</p>}
    {lost && <>
      <FieldSet className="gap-3">
        <FieldLegend id={`${ids}-what`} variant="label">What goes live</FieldLegend>
        <RadioGroup name="put-live-what" aria-labelledby={`${ids}-what`} value={what} disabled={busy} onValueChange={(value: unknown) => setWhat(value === "files" ? "files" : "both")}>
          {liveWhats.map((option) => <div key={option.value} className="flex items-start gap-2">
            <RadioGroupItem value={option.value} id={`${ids}-${option.value}`} className="mt-0.5" aria-describedby={`${ids}-${option.value}-text`} data-testid={`put-live-what-${option.value}`} />
            <div className="flex min-w-0 flex-col gap-1">
              <Label htmlFor={`${ids}-${option.value}`}>{option.label}</Label>
              <span id={`${ids}-${option.value}-text`} className="text-sm text-muted-foreground wrap-anywhere">{option.text(live.domain)}</span>
            </div>
          </div>)}
        </RadioGroup>
      </FieldSet>
      <Alert variant="warning" data-testid="put-live-lost" data-what={what}>
        <TriangleAlert aria-hidden="true" />
        <AlertTitle className="wrap-anywhere">{lost.title}</AlertTitle>
        <AlertDescription className="flex flex-col gap-2">{lost.lines.map((line) => <div key={line}>{line}</div>)}</AlertDescription>
      </Alert>
      <ul className="m-0 flex list-disc flex-col gap-1 ps-5 text-sm text-foreground marker:text-muted-foreground" data-testid="put-live-happens">
        {whatHappens(live.domain).map((line) => <li key={line} className="wrap-anywhere">{line}</li>)}
      </ul>
      <Field data-invalid={error ? true : undefined}>
        <FieldLabel htmlFor={`${ids}-confirm`}>Type <span className="font-mono wrap-anywhere" translate="no">{live.domain}</span> to confirm</FieldLabel>
        <Input ref={field} id={`${ids}-confirm`} name="confirm_domain" className="font-mono" type="text" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no" required readOnly={busy}
          aria-invalid={error ? true : undefined} aria-describedby={error ? `${ids}-confirm-error` : undefined} value={typed}
          onChange={(event) => { setTyped(event.target.value); if (error) setError(checkConfirmDomain(live.domain, event.target.value)); }}
          onBlur={() => { if (typed) setError(checkConfirmDomain(live.domain, typed)); }} data-testid="put-live-confirm" />
        {error && <FieldError id={`${ids}-confirm-error`}><span className="sr-only">Error: </span>{error}</FieldError>}
      </Field>
    </>}
    {failed && <ProblemAlert problem={failed} testId="put-live-refused" />}
    <DialogFooter>
      <DialogClose render={<Button type="button" variant="outline" />} disabled={busy} data-testid="put-live-cancel">Keep the website as it is</DialogClose>
      {lost && <BusyButton type="submit" variant="destructive" busy={busy} busyLabel="Starting…" data-testid="put-live-start">{putButton[what]}</BusyButton>}
    </DialogFooter>
  </form>;
}

export function CopyRow({ copy, state, onOpen }: { copy: Named; state: PutLiveState; onOpen: (copy: Named) => void }) {
  return <li className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-2" data-testid="put-live-copy">
    <Link to="/websites/sites/$accountId" params={{ accountId: copy.account_id }} className={`${link} min-w-0 text-sm wrap-anywhere`}><bdi translate="no">{copy.domain}</bdi></Link>
    <PutLiveButton copy={copy} state={state} onOpen={onOpen} />
  </li>;
}
