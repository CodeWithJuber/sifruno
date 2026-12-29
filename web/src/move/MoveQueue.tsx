import { useEffect, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { ArrowRight, Circle, CircleCheck, CircleMinus, CircleX, Eye, EyeOff, LoaderCircle, ShieldAlert, ShieldCheck, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { formatBytes } from "@/lib/format";
import { checkWHMAddress, checkWHMSecret, preferredHostKey } from "@/lib/migration-api";
import type { SourceAccount } from "@/lib/migration-api";
import type { PhpChoice } from "@/lib/migration-php";
import { groupNotes, notePart } from "@/lib/move-page";
import { busyRetryMs, countLines, nextIndex, notCarriedBefore, queueLine, queueOver, queueSummary, reportNotCarried, resumeNote, reviewSelection, reviewTitle, runningIndex, startChoice, waitingLine } from "@/lib/move-queue";
import type { LineState, QueueItem } from "@/lib/move-queue";
import { NoteGroups, ProblemBox, StopConfirm, focusFirst, movePanel } from "@/MoveParts";
import type { useMoveQueue } from "@/move-state";
import { RetryButton } from "@/components/retry-button";
import { BusyButton } from "@/websites/busy-button";

// Several hosting accounts from one cPanel server, as one list: the
// combined review (QueueReview), then the list as it runs and its report
// (QueueRun). What is sent and kept lives in move-state.ts useMoveQueue;
// the words in lib/move-queue.ts.

// A name with no place to break wraps where it must, not inside every word.
const accountName = (domain: string, user: string) => <><bdi className="font-medium wrap-anywhere text-foreground" translate="no">{domain || user}</bdi>{domain && <> <code className="text-xs wrap-anywhere text-muted-foreground" translate="no">{user}</code></>}</>;

// ---- The review: Not carried first, then each group ---------------------------------

export function QueueReview({ accounts, selected, busy, onBack, onStart }: {
  accounts: SourceAccount[]; selected: string[]; busy: boolean; onBack: () => void; onStart: (items: QueueItem[]) => void;
}) {
  const review = useMemo(() => reviewSelection(accounts, selected), [accounts, selected]);
  const [choices, setChoices] = useState<Record<string, PhpChoice>>({});
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { headingRef.current?.focus(); }, []);
  const moving = [...review.choose, ...review.ready];
  // The list runs in the old server's order, as the review shows it.
  const order = accounts.filter((a) => moving.includes(a));
  const start = () => onStart(order.map((a) => ({ user: a.user, domain: a.domain, state: "waiting", ...(startChoice(a.php_plan, choices[a.user] ?? "install") ? { php: startChoice(a.php_plan, choices[a.user] ?? "install") } : {}) })));
  return <section className={`${movePanel} flex flex-col gap-6`} aria-labelledby="move-queue-review-heading" data-testid="move-queue-review">
    <div className="flex flex-col gap-1">
      <h2 id="move-queue-review-heading" ref={headingRef} tabIndex={-1} className="break-words outline-none">{reviewTitle(review)}</h2>
      <p>The server copies one website at a time, in this order. Nothing is copied until you press Start, and no website is switched over: each one's Cutover stays on its own page.</p>
    </div>

    <section className="flex flex-col gap-2" aria-labelledby="move-queue-not-carried" data-testid="move-queue-not-carried">
      <h3 id="move-queue-not-carried" className="text-base">Not carried</h3>
      <ul className="flex list-disc flex-col gap-2 ps-6 text-sm text-foreground marker:text-muted-foreground">
        {notCarriedBefore(review.choose, choices).map((line) => <li key={line} className="min-w-0 wrap-break-word">{line}</li>)}
      </ul>
    </section>

    {review.cannot.length > 0 && <section className="flex flex-col gap-2" aria-labelledby="move-queue-cannot" data-testid="move-queue-cannot">
      <h3 id="move-queue-cannot" className="text-base">Cannot be moved, left out ({review.cannot.length})</h3>
      <ul role="list" className="flex flex-col gap-2">
        {review.cannot.map((c) => <li key={c.user} className="flex min-w-0 flex-col gap-1 rounded-lg border border-border p-3 text-sm" data-user={c.user}>
          <span className="min-w-0">{accountName(c.domain, c.user)}</span>
          <span className="wrap-break-word text-muted-foreground">{c.why}</span>
        </li>)}
      </ul>
    </section>}

    {review.choose.length > 0 && <section className="flex flex-col gap-2" aria-labelledby="move-queue-choose" data-testid="move-queue-choose">
      <h3 id="move-queue-choose" className="text-base">Needs a choice ({review.choose.length})</h3>
      <p className="text-sm">Their PHP version is not on this server. Installing it first is the default; nothing is installed until its copy starts.</p>
      <ul role="list" className="flex flex-col gap-3">
        {review.choose.map((a) => {
          const plan = a.php_plan!;
          const choice = startChoice(plan, choices[a.user] ?? "install");
          const id = `move-queue-php-${a.user}`;
          return <li key={a.user} className="min-w-0" data-user={a.user}>
            <FieldSet className="gap-2 rounded-lg border border-border p-3" data-testid={id}>
              <FieldLegend id={`${id}-legend`} variant="label" className="mb-0 min-w-0">{accountName(a.domain, a.user)}</FieldLegend>
              <RadioGroup value={choice} onValueChange={(value) => setChoices((c) => ({ ...c, [a.user]: value === "nearest" ? "nearest" : "install" }))} aria-labelledby={`${id}-legend`} disabled={busy}>
                <FieldLabel htmlFor={`${id}-install`}><Field orientation="horizontal">
                  <RadioGroupItem value="install" id={`${id}-install`} data-testid={`${id}-install`} />
                  <FieldContent><FieldTitle>Install PHP {plan.php} first</FieldTitle><FieldDescription className="text-start">The website keeps its version.</FieldDescription></FieldContent>
                </Field></FieldLabel>
                {plan.php_nearest && <FieldLabel htmlFor={`${id}-nearest`}><Field orientation="horizontal">
                  <RadioGroupItem value="nearest" id={`${id}-nearest`} data-testid={`${id}-nearest`} />
                  <FieldContent><FieldTitle>Use PHP {plan.php_nearest}, already installed</FieldTitle><FieldDescription className="text-start">Code written for PHP {plan.php} may not work on it.</FieldDescription></FieldContent>
                </Field></FieldLabel>}
              </RadioGroup>
            </FieldSet>
          </li>;
        })}
      </ul>
    </section>}

    {review.ready.length > 0 && <section className="flex flex-col gap-2" aria-labelledby="move-queue-ready" data-testid="move-queue-ready">
      <h3 id="move-queue-ready" className="text-base">Ready ({review.ready.length})</h3>
      <ul role="list" className="flex flex-col divide-y divide-border rounded-lg border border-border">
        {review.ready.map((a) => <li key={a.user} className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-3 gap-y-1 p-3 text-sm" data-user={a.user}>
          <span className="min-w-0">{accountName(a.domain, a.user)}</span>
          <span className="text-muted-foreground tabular-nums">PHP {a.php_plan?.php ?? (a.php_source || "not named")} · {formatBytes(a.disk_used_mib * 1024 * 1024)}</span>
        </li>)}
      </ul>
    </section>}

    <div className="flex flex-wrap gap-2">
      {moving.length > 0 && <Button type="button" onClick={start} disabled={busy} data-testid="move-queue-start">Start moving {moving.length === 1 ? "1 website" : `${moving.length} websites`}</Button>}
      <Button type="button" variant="outline" onClick={onBack} disabled={busy} data-testid="move-queue-back">Back to the list</Button>
    </div>
  </section>;
}

// ---- The list as it runs -------------------------------------------------------------

const lineIcon: Record<LineState, typeof Circle> = { waiting: Circle, copying: LoaderCircle, copied: CircleCheck, failed: CircleX, skipped: CircleMinus, stopped: CircleMinus, unknown: TriangleAlert };
const lineTone: Record<LineState, string> = { waiting: "text-muted-foreground", copying: "text-primary motion-safe:animate-spin", copied: "text-success", failed: "text-destructive", skipped: "text-muted-foreground", stopped: "text-muted-foreground", unknown: "text-warning" };

type Queue = ReturnType<typeof useMoveQueue>;

// The WHM login for the next account. It lives in this form's state until
// it is sent, and is cleared once the connection is made, as on the first
// connection; nothing keeps it for the account after.
function NextLogin({ mq, domain }: { mq: Queue; domain: string }) {
  const [address, setAddress] = useState(mq.queue?.address ?? "");
  const [secret, setSecret] = useState<"token" | "password">("token");
  const [value, setValue] = useState("");
  const [show, setShow] = useState(false);
  const [touched, setTouched] = useState(false);
  const addressProblem = checkWHMAddress(address), secretProblem = checkWHMSecret(secret, value);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { headingRef.current?.focus(); }, []);
  const certificateRef = useRef<HTMLDivElement>(null);
  useEffect(() => { if (mq.certificate) certificateRef.current?.focus(); }, [mq.certificate]);
  const send = (fingerprint?: string) => mq.connect({ address, token: secret === "token" ? value : "", password: secret === "password" ? value : "" }, secret, () => { setValue(""); setShow(false); setTouched(false); }, fingerprint);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (addressProblem || secretProblem) { focusFirst(Boolean(addressProblem) && "move-queue-address", Boolean(secretProblem) && "move-queue-secret"); return; }
    send();
  };
  return <form noValidate onSubmit={submit} autoComplete="off" className="flex flex-col gap-4 rounded-lg border border-primary/40 bg-muted p-4" data-testid="move-queue-login">
    <div className="flex flex-col gap-1">
      <h3 ref={headingRef} tabIndex={-1} className="text-base break-words outline-none">Sign in to WHM again for <bdi translate="no">{domain}</bdi></h3>
      <p className="text-sm">The connection to the old server ended with the last copy: Sifruno removes its key from the old server after each website. Your login is sent once for this website and not kept.</p>
      {!mq.driving && <p className="text-sm" data-testid="move-queue-other-tab">Another tab, or this one before a reload, ran this list. Signing in here runs it from this tab.</p>}
    </div>
    {mq.dropped && !mq.problem && <div data-testid="move-queue-dropped"><ProblemBox problem={mq.dropped} /></div>}
    {mq.certificate && <Alert variant="warning" data-testid="move-queue-certificate">
      <ShieldAlert aria-hidden="true" />
      <AlertTitle ref={certificateRef} tabIndex={-1} className="outline-none">Check WHM's certificate</AlertTitle>
      <AlertDescription className="flex flex-col gap-3">
        <div>This server does not trust it, so your login was not sent. Trust it only if WHM shows the same fingerprint (Service Configuration › Manage Service SSL Certificates).</div>
        <code className="rounded-lg border border-border bg-card p-2 font-mono text-xs break-all text-foreground">{mq.certificate.fingerprint}</code>
        <div className="flex flex-wrap gap-2">
          <Button type="button" disabled={Boolean(mq.busy)} onClick={() => { headingRef.current?.focus(); send(mq.certificate!.fingerprint); }} data-testid="move-queue-certificate-trust"><ShieldCheck aria-hidden="true" data-icon="inline-start" />Trust this certificate</Button>
          <Button type="button" variant="outline" disabled={Boolean(mq.busy)} onClick={mq.dismissCertificate}>Cancel</Button>
        </div>
      </AlertDescription>
    </Alert>}
    <FieldGroup>
      <Field data-invalid={touched && Boolean(addressProblem)}>
        <FieldLabel htmlFor="move-queue-address">WHM address</FieldLabel>
        <Input id="move-queue-address" value={address} onChange={(e) => setAddress(e.target.value)} inputMode="url" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false}
          aria-invalid={touched && Boolean(addressProblem)} aria-describedby={touched && addressProblem ? "move-queue-address-error" : undefined} data-testid="move-queue-address" />
        {touched && addressProblem && <FieldError id="move-queue-address-error">{addressProblem}</FieldError>}
      </Field>
      <FieldSet>
        <FieldLegend variant="label">Sign in to WHM as root with</FieldLegend>
        <RadioGroup value={secret} onValueChange={(v) => { setSecret(v === "password" ? "password" : "token"); setValue(""); setShow(false); }} className="flex flex-col gap-2 sm:flex-row sm:gap-6">
          <Field orientation="horizontal"><RadioGroupItem value="token" id="move-queue-kind-token" /><FieldLabel htmlFor="move-queue-kind-token" className="font-normal">An API token</FieldLabel></Field>
          <Field orientation="horizontal"><RadioGroupItem value="password" id="move-queue-kind-password" /><FieldLabel htmlFor="move-queue-kind-password" className="font-normal">Root's password</FieldLabel></Field>
        </RadioGroup>
      </FieldSet>
      <Field data-invalid={touched && Boolean(secretProblem)}>
        <FieldLabel htmlFor="move-queue-secret">{secret === "token" ? "WHM API token" : "Root's password"}</FieldLabel>
        <div className="flex gap-2">
          <Input id="move-queue-secret" className="min-w-0 flex-1" type={show ? "text" : "password"} value={value} onChange={(e) => setValue(e.target.value)} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} enterKeyHint="go"
            aria-invalid={touched && Boolean(secretProblem)} aria-describedby={touched && secretProblem ? "move-queue-secret-error" : undefined} data-testid="move-queue-secret" />
          <Button type="button" variant="outline" className="shrink-0" aria-pressed={show} aria-controls="move-queue-secret" onClick={() => setShow((v) => !v)}>
            {show ? <EyeOff aria-hidden="true" data-icon="inline-start" /> : <Eye aria-hidden="true" data-icon="inline-start" />}Show
          </Button>
        </div>
        {touched && secretProblem && <FieldError id="move-queue-secret-error">{secretProblem}</FieldError>}
      </Field>
    </FieldGroup>
    {mq.problem && <ProblemBox problem={mq.problem} />}
    {!mq.certificate && <div><BusyButton type="submit" busy={Boolean(mq.busy)} busyLabel="Connecting…" data-testid="move-queue-connect">{mq.problem ? "Try again" : "Connect and start"}</BusyButton></div>}
  </form>;
}

// A new connection showed another SSH key than the one confirmed for this
// list, or none was confirmed on this page yet (after a reload): the list
// stops and asks, as the first connection did.
function OtherKey({ mq }: { mq: Queue }) {
  const key = mq.offered ? preferredHostKey(mq.offered.host_keys) : undefined;
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { headingRef.current?.focus(); }, []);
  if (!mq.offered || !key) return null;
  const other = Boolean(mq.confirmedKey);
  return <div className={`flex flex-col gap-3 rounded-lg border p-4 ${other ? "border-warning bg-warning-surface" : "border-border bg-muted"}`} data-testid="move-queue-confirm" data-other={other || undefined}>
    <h3 ref={headingRef} tabIndex={-1} className="text-base break-words outline-none">{other ? "The old server shows another SSH key" : <>Confirm the SSH key of <bdi translate="no">{mq.offered.host}</bdi></>}</h3>
    <p className="text-sm text-foreground">{other ? "It is not the one you confirmed for the first website of this list. " : "This page does not hold the key you confirmed before the reload, so it asks once more. "}Compare it on the old server (<code>ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code>); if it is not the same, stop: something else answered at <bdi translate="no">{mq.offered.host}</bdi>.</p>
    <code className="rounded-lg border border-border bg-card p-2 font-mono text-xs break-all text-foreground">{key.type} {key.fingerprint}</code>
    {mq.problem && <ProblemBox problem={mq.problem} onRetry={mq.retry} />}
    <div><Button type="button" onClick={mq.confirm} disabled={Boolean(mq.busy)} focusableWhenDisabled data-testid="move-queue-confirm-fp"><ShieldCheck aria-hidden="true" data-icon="inline-start" />Confirm and continue</Button></div>
  </div>;
}

export function QueueRun({ mq }: { mq: Queue }) {
  const q = mq.queue!;
  const { jobs } = mq;
  const over = queueOver(q, jobs);
  const running = runningIndex(q, jobs);
  const next = nextIndex(q);
  const counts = countLines(q, jobs);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { headingRef.current?.focus(); }, [over]);
  const done = counts.copied + counts.failed + counts.skipped + counts.stopped + counts.unknown;
  const title = over ? "Moving several websites: report" : q.stopping ? "Stopping after the copy that runs" : `Moving ${q.items.length} websites from ${q.host}`;
  return <section className={`${movePanel} flex flex-col gap-6`} aria-labelledby="move-queue-heading" data-testid="move-queue" data-over={over || undefined}>
    <div className="flex flex-col gap-1">
      <h2 id="move-queue-heading" ref={headingRef} tabIndex={-1} className="break-words outline-none">{title}</h2>
      {!over && <p data-testid="move-queue-status">{done} of {q.items.length} done. One website is copied at a time: this server makes one website at a time. You can leave this page; a copy that runs goes on, and this list picks up again here.</p>}
    </div>
    {mq.resumed && !over && <Alert variant="info" data-testid="move-queue-resumed"><AlertDescription>{resumeNote(q)}</AlertDescription></Alert>}
    {over ? <QueueReport mq={mq} /> : <>
      {mq.refused && next >= 0 && <ProblemBox problem={mq.refused}>
        {mq.refused.status === 401
          // The panel's sign-in ended: reloading shows the sign-in form, and this browser kept the list.
          ? <Button size="sm" onClick={() => window.location.reload()} data-testid="move-queue-sign-in">Sign in again</Button>
          : <>
            <RetryButton variant="default" onRetry={mq.retryStart} data-testid="move-queue-retry" />
            <Button size="sm" variant="outline" disabled={Boolean(mq.busy)} onClick={mq.leaveOut} data-testid="move-queue-leave-out">Leave it out and go on</Button>
          </>}
      </ProblemBox>}
      {mq.readProblem && <div data-testid="move-queue-read-problem" data-status={mq.readProblem.status}>
        <ProblemBox problem={mq.readProblem}>
          {mq.readProblem.status === 401 && <Button size="sm" onClick={() => window.location.reload()} data-testid="move-queue-sign-in">Sign in again</Button>}
        </ProblemBox>
      </div>}
      {mq.slotWait && next >= 0 && <Alert variant="info" data-testid="move-queue-waiting"><LoaderCircle aria-hidden="true" className="motion-safe:animate-spin" /><AlertDescription>{waitingLine(q.items[next].domain || q.items[next].user, busyRetryMs / 1000)}</AlertDescription></Alert>}
      {mq.ask === "login" && next >= 0 && <NextLogin mq={mq} domain={q.items[next].domain || q.items[next].user} />}
      {mq.ask === "confirm" && <OtherKey mq={mq} />}
      <QueueLines mq={mq} next={running < 0 ? next : -1} />
      {!q.stopping && <div className="flex flex-wrap gap-2">
        <StopConfirm label="Stop after this one" title="Stop the list?" busy={false} onStop={mq.stop} testId="move-queue-stop"
          what="The copy that runs now finishes. No other website starts; the ones still waiting are listed as not started, and you can move them later. Nothing already copied is undone." />
      </div>}
    </>}
    <div role="status" className="sr-only">{mq.busy}</div>
  </section>;
}

function QueueLines({ mq, next }: { mq: Queue; next: number }) {
  const q = mq.queue!;
  return <ol role="list" aria-label="Websites in this list" className="flex flex-col divide-y divide-border rounded-lg border border-border" data-testid="move-queue-lines">
    {q.items.map((item, i) => {
      const job = item.job ? mq.jobs[item.job] : undefined;
      const line = queueLine(item, job, i === next);
      const Icon = lineIcon[line.state];
      return <li key={item.user} className="flex min-w-0 items-start gap-3 p-3 text-sm" data-user={item.user} data-state={line.state} aria-current={line.state === "copying" ? "step" : undefined}>
        <Icon className={`mt-0.5 size-4 shrink-0 ${lineTone[line.state]}`} aria-hidden="true" />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="min-w-0">{accountName(item.domain, item.user)}</span>
          {line.detail && <span className="wrap-break-word text-muted-foreground">{line.detail}</span>}
        </span>
        <span className="shrink-0 text-xs font-medium text-foreground">{line.label}</span>
      </li>;
    })}
  </ol>;
}

// The report: Not carried first (what each move's own record says it left
// out or changed), then each website with a link to its move, where its
// last steps are. Cutover is never done here.
function QueueReport({ mq }: { mq: Queue }) {
  const q = mq.queue!;
  const summary = queueSummary(q, mq.jobs);
  const notes = reportNotCarried(q, mq.jobs);
  return <div className="flex flex-col gap-6" data-testid="move-queue-report">
    <Alert variant={summary.tone} data-testid="move-queue-summary">
      {summary.tone === "success" ? <CircleCheck aria-hidden="true" /> : <TriangleAlert aria-hidden="true" />}
      <AlertTitle>{summary.title}</AlertTitle>
      <AlertDescription>{[summary.left, "No website was switched over: each copied one waits for its last steps (compare, mark ready, change DNS) on its own page."].filter(Boolean).join(" ")}</AlertDescription>
    </Alert>
    <section className="flex flex-col gap-2" aria-labelledby="move-queue-report-not-carried" data-testid="move-queue-report-not-carried">
      <h3 id="move-queue-report-not-carried" className="text-base">Not carried</h3>
      <p className="text-sm text-foreground">Email and DNS stay on the old server for now, for every website. If this server hosts email, a website's Email page brings its mailboxes, their old mail and then its new mail, once email is on for the website. That takes the old server's WHM login for root, or root SSH access to it.</p>
      {notes.length === 0 && <p className="text-sm">The moves noted nothing else.</p>}
      {notes.map((n) => <div key={n.user} className="flex min-w-0 flex-col gap-1" data-user={n.user}>
        <h4 className="text-sm font-medium break-all"><bdi translate="no">{n.domain}</bdi> <span className="font-normal text-muted-foreground tabular-nums">({n.notes.length})</span></h4>
        <NoteGroups groups={groupNotes(n.notes, (t) => notePart(t))} render={(t) => t} />
      </div>)}
    </section>
    <section className="flex flex-col gap-2" aria-labelledby="move-queue-report-sites">
      <h3 id="move-queue-report-sites" className="text-base">Each website</h3>
      <ul role="list" className="flex flex-col divide-y divide-border rounded-lg border border-border" data-testid="move-queue-report-lines">
        {q.items.map((item) => {
          const job = item.job ? mq.jobs[item.job] : undefined;
          const line = queueLine(item, job);
          const real = job && job !== "missing" ? job : undefined;
          return <li key={item.user} className="flex min-w-0 flex-col gap-2 p-3 text-sm" data-user={item.user} data-state={line.state}>
            <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
              <span className="min-w-0">{accountName(item.domain, item.user)}</span>
              <Badge variant={line.tone === "success" ? "success" : line.tone === "danger" ? "destructive" : line.tone === "warning" ? "warning" : "secondary"}>{line.label}</Badge>
            </div>
            {line.detail && <span className="wrap-break-word text-muted-foreground">{line.detail}</span>}
            {item.job && <div className="flex flex-wrap gap-2">
              <Link to="/websites/move/$jobId" params={{ jobId: item.job }} className={buttonVariants({ size: "sm", variant: line.state === "copied" ? "default" : "outline" })} data-testid={`move-queue-open-${item.user}`}>
                {line.state === "copied" ? "Its last steps" : "What happened"}<span className="sr-only">: {item.domain || item.user}</span><ArrowRight className="rtl:rotate-180" aria-hidden="true" data-icon="inline-end" />
              </Link>
              {real?.state === "succeeded" && real.result?.account_id && <Link to="/websites/sites/$accountId" params={{ accountId: real.result.account_id }} className={buttonVariants({ size: "sm", variant: "outline" })}>
                Open the website's page<span className="sr-only">: {item.domain || item.user}</span>
              </Link>}
            </div>}
          </li>;
        })}
      </ul>
    </section>
    <div><Button type="button" variant="outline" onClick={mq.finish} data-testid="move-queue-finish">Done with this list</Button></div>
  </div>;
}
