import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { Textarea } from "@/components/ui/textarea";
import { answeredRequests, answerProblem, answerRequest, awaitsEmail, CustomerRequestError, emailNews, getCustomerRequests, kindWords, mostAnswered, myRequestsRoute, noEmailWhy, noteLimit, openRequests, requestsRoute, stateWords, toldWords, whatFailed, whereResellerChanges, whereToChange, withAnswer } from "@/lib/customer-requests";
import type { CustomerRequest, CustomerRequests, RequestAnswer } from "@/lib/customer-requests";
import { formatNumber } from "@/lib/format";
import { noteCount } from "@/lib/website-note";
import { useShell } from "@/shell/context";
import { ago, requestTone, Words } from "@/websites/AskHost";
import { BusyButton } from "@/websites/busy-button";
import { useAnnouncer, useChange, useRead } from "@/websites/state";
import { linkButton } from "@/WebsitesPage";

// Requests: what customers asked for about their websites, the ones that
// wait on top, each with a link to where the admin changes it. An answer
// tells the customer and changes nothing on the website. A reseller has the
// page for its own customers (mine): it changes what it can itself and asks
// its host for the rest, and an admin viewing as it answers nothing. The
// words, the checks and the requests are lib/customer-requests.ts.

const panel = "rounded-lg border border-border bg-card";
const inlineLink = "font-medium text-primary underline-offset-4 hover:underline";
const page = 20;

export function RequestsPage({ mine }: { mine: boolean }) {
  const { viewer, setOpenRequests } = useShell();
  const allowed = mine ? Boolean(viewer.session?.reseller) && viewer.can(myRequestsRoute) : viewer.can(requestsRoute);
  const load = useCallback((signal: AbortSignal) => getCustomerRequests({ signal, mine }), [mine]);
  const { data, problem, loading, retry, latest, replace } = useRead<CustomerRequests>("requests", load, whatFailed.list, allowed);
  const waiting = data?.open;
  // The menu counts what this page counts.
  useEffect(() => { if (waiting !== undefined) setOpenRequests(waiting); }, [waiting, setOpenRequests]);
  const seen = useRef(new Map<string, number>());
  useEffect(() => {
    if (!data || !awaitsEmail(data, seen.current, performance.now())) return;
    const timer = setTimeout(() => void retry(), 3000);
    return () => clearTimeout(timer);
  }, [data, retry]);
  if (!allowed) return null;
  return <div className="flex w-full flex-col gap-6" data-testid="requests-page">
    {problem && <ProblemAlert problem={data ? { ...problem, next: `${problem.next} The list is from the last successful read.`.trim() } : problem} onRetry={retry} retrying={loading} testId="requests-problem" />}
    {!data && !problem && <div role="status" aria-label="Loading the requests…" className="flex flex-col gap-3"><Skeleton className="h-6 w-64" /><Skeleton className="h-32" /></div>}
    {data && (data.items.length === 0
      ? <Empty className={panel} data-testid="requests-empty">
        <EmptyHeader>
          <EmptyTitle level={2}>{mine ? "No customer of yours has asked for anything" : "No customer has asked for anything"}</EmptyTitle>
          <EmptyDescription>A customer can ask for more disk space, more mailboxes, another PHP version or something else on its website's Overview. What it asks for comes here.{!mine && " Customers of a reseller ask their reseller instead."}</EmptyDescription>
        </EmptyHeader>
      </Empty>
      : <Lists list={data} mine={mine} reading={loading} reread={retry} onAnswered={(answered) => replace(withAnswer(latest() ?? data, answered))} />)}
  </div>;
}

function Lists({ list, mine, reading, reread, onAnswered }: { list: CustomerRequests; mine: boolean; reading: boolean; reread: () => Promise<unknown>; onAnswered: (answered: CustomerRequest) => void }) {
  const { viewer } = useShell();
  const viewing = Boolean(viewer.session?.view_as);
  const { text: said, announcer } = useAnnouncer();
  const change = useChange<RequestAnswer>(announcer);
  const [answering, setAnswering] = useState("");
  // What is written for each request, so that answering another one first
  // loses nothing.
  const [notes, setNotes] = useState<Record<string, string>>({});
  const keep = (id: string, note: string) => setNotes((all) => ({ ...all, [id]: note }));
  const [more, setMore] = useState(page);
  const heading = useRef<HTMLHeadingElement>(null);
  const before = useRef<CustomerRequests>(undefined);
  useEffect(() => {
    const news = emailNews(before.current, list);
    before.current = list;
    if (news) announcer.say("email", news);
  }, [list, announcer]);
  const waiting = openRequests(list), answered = answeredRequests(list);
  const failure = change.failed("done") ?? change.failed("declined");
  // Somebody else answered it, or the customer withdrew it.
  const [stale, setStale] = useState(false);
  const clear = () => { change.reset(); setStale(false); };
  const answer = async (request: CustomerRequest, state: RequestAnswer, note: string, email: boolean) => {
    setStale(false);
    const ok = await change.run(state, whatFailed.answer, () => answerRequest(request, state, note, email, viewer.session?.csrf_token ?? "", mine).catch((error: unknown) => {
      if (error instanceof CustomerRequestError) setStale(error.stale);
      throw error;
    }), (now) => { onAnswered(now); return `${state === "done" ? "Marked as done" : "Declined"}.${now.customer_reads ? ` ${request.customer} reads it on the Overview of ${request.domain}.` : ""}${now.told ? " The panel now emails it that there is an answer." : ""}`; });
    if (ok) { setAnswering(""); keep(request.id, ""); heading.current?.focus({ preventScroll: true }); }
  };
  const again = async () => { await reread(); clear(); setAnswering(""); heading.current?.focus({ preventScroll: true }); };
  return <>
    <div aria-live="polite" className="sr-only">{said}</div>
    {change.notice && <Alert variant="info" data-testid="requests-notice"><AlertDescription className="wrap-anywhere">{change.notice}</AlertDescription></Alert>}
    <section aria-labelledby="requests-open" className="flex min-w-0 flex-col gap-3">
      {viewing && <p className="max-w-prose text-sm text-foreground" data-testid="requests-viewing">You are viewing the panel as this reseller, so you can read what its customers ask for and not answer.</p>}
      <h2 id="requests-open" ref={heading} tabIndex={-1} className="outline-none">Waiting for an answer <span className="font-normal text-muted-foreground tabular-nums" data-testid="requests-open-count">({formatNumber(waiting.length)})</span></h2>
      {waiting.length === 0
        ? <p className={`${panel} p-4 text-sm text-muted-foreground`} data-testid="requests-none-open">Every request is answered.</p>
        : <ul role="list" aria-busy={reading} className={`${panel} m-0 list-none divide-y divide-border p-0`} data-testid="requests-open-list">
          {waiting.map((request) => <Item key={request.id} request={request} mine={mine}>
            {answering === request.id
              ? <AnswerForm request={request} busy={change.busy} failure={failure && <ProblemAlert problem={failure} {...(stale ? { onRetry: again, retrying: reading, retryLabel: "Load the requests again" } : {})} testId="requests-answer-problem" />}
                onAnswer={(state, note, email) => void answer(request, state, note, email)} onCancel={() => { clear(); setAnswering(""); keep(request.id, ""); heading.current?.focus({ preventScroll: true }); }}
                mine={mine} noEmail={noEmailWhy(list, request, mine)} note={notes[request.id] ?? ""} onNote={(note) => keep(request.id, note)} />
              : !viewing && <div className="flex flex-wrap items-center gap-2">
                <Button type="button" size="sm" disabled={change.busy !== undefined} onClick={() => { clear(); setAnswering(request.id); }} data-testid="requests-answer">Answer<span className="sr-only"> {request.customer}: {kindWords[request.kind]}</span></Button>
                <ChangeLink request={request} mine={mine} />
              </div>}
          </Item>)}
        </ul>}
    </section>
    {answered.length > 0 && <section aria-labelledby="requests-answered" className="flex min-w-0 flex-col gap-3">
      <SectionHeader id="requests-answered" title="Answered">Kept for 90 days, at most {formatNumber(mostAnswered(mine))} of them.</SectionHeader>
      <ul role="list" aria-busy={reading} className={`${panel} m-0 list-none divide-y divide-border p-0`} data-testid="requests-answered-list">
        {answered.slice(0, more).map((request) => <Item key={request.id} request={request} mine={mine}>
          {request.note && <div className="flex flex-col gap-1 rounded-lg bg-muted p-3 text-sm">
            <span className="font-medium">Your note to the customer</span>
            <Words text={request.note} testId="requests-note" />
          </div>}
          {request.told && <p className="text-xs text-muted-foreground wrap-anywhere" data-testid="requests-told" data-told={request.told}>{toldWords[request.told]}{request.told_why && <> <span>{request.told_why}</span></>}{request.told === "waiting" && request.told_why && <> The panel tries again, for a day after the answer.</>}</p>}
        </Item>)}
      </ul>
      {answered.length > more && <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => setMore(more + page)} data-testid="requests-more">Show more</Button>}
    </section>}
  </>;
}

function Item({ request, mine, children }: { request: CustomerRequest; mine: boolean; children: ReactNode }) {
  // A reseller has every website its customers have; one that was taken off
  // both may open no longer.
  const opens = !mine || request.customer_reads;
  return <li className="flex min-w-0 flex-col gap-3 p-4" data-testid="requests-item" data-id={request.id} data-state={request.state}>
    <div className="flex min-w-0 flex-col gap-1 text-sm">
      <h3 className="wrap-anywhere">{kindWords[request.kind]}</h3>
      <span className="wrap-anywhere">
        For {opens ? <Link to="/websites/sites/$accountId" params={{ accountId: request.account_id }} className={inlineLink} data-testid="requests-website"><bdi translate="no">{request.domain}</bdi></Link> : <bdi translate="no" data-testid="requests-website">{request.domain}</bdi>}, from <Customer request={request} mine={mine} />
      </span>
      {request.state !== "open" && <StatusLight tone={requestTone[request.state]} label={stateWords[request.state]} />}
      <span className="text-xs text-muted-foreground wrap-anywhere">
        Sent {ago(request.sent_at)}{request.sent_by !== request.customer && <> by <bdi translate="no">{request.sent_by}</bdi></>}
        {request.answered_at && <>, answered {ago(request.answered_at)} {request.answered_by ? <>by <bdi translate="no">{request.answered_by}</bdi></> : "with the access key"}</>}
      </span>
      {request.text && <Words text={request.text} className="mt-1" testId="requests-text" />}
    </div>
    {children}
  </li>;
}

// The customer's login by its name, with its page; a login that was removed
// since has none, and a reseller has no such page.
function Customer({ request, mine }: { request: CustomerRequest; mine: boolean }) {
  if (!request.customer_there) return <><bdi translate="no">{request.customer}</bdi>, whose login was removed</>;
  if (mine) return <span data-testid="requests-customer"><bdi translate="no">{request.customer}</bdi>{request.customer_name && <> (<bdi>{request.customer_name}</bdi>)</>}</span>;
  return <><Link to="/customers/logins/$username" params={{ username: request.customer }} className={inlineLink} data-testid="requests-customer"><bdi translate="no">{request.customer}</bdi></Link>{request.customer_name && <> (<bdi>{request.customer_name}</bdi>)</>}</>;
}

// Where the admin, or the reseller, changes what is asked for.
function ChangeLink({ request, mine }: { request: CustomerRequest; mine: boolean }) {
  const admins = whereToChange[request.kind];
  const places = mine ? whereResellerChanges[request.kind] : admins && [admins];
  if (!places || (mine && !request.customer_reads)) return null;
  return places.map((where) => <Link key={where.label} to={where.to} hash={where.hash} params={{ accountId: request.account_id }} className={linkButton("outline", "", "sm")} data-testid="requests-change">{where.label}<span className="sr-only"> of <bdi translate="no">{request.domain}</bdi></span></Link>);
}

function AnswerForm({ request, mine, noEmail, note, onNote, busy, failure, onAnswer, onCancel }: { request: CustomerRequest; mine: boolean; noEmail: string; note: string; onNote: (note: string) => void; busy?: RequestAnswer; failure: ReactNode; onAnswer: (state: RequestAnswer, note: string, email: boolean) => void; onCancel: () => void }) {
  const ids = useId();
  const field = useRef<HTMLTextAreaElement>(null);
  useEffect(() => field.current?.focus(), []);
  const wrong = answerProblem(note);
  const canEmail = !mine && request.customer_reads && noEmail === "";
  const [email, setEmail] = useState(true);
  const press = (state: RequestAnswer) => {
    if (busy) return;
    if (wrong) { field.current?.focus(); return; }
    onAnswer(state, note, canEmail && email);
  };
  // Enter in the field is a new line; only a press answers.
  const submit = (event: FormEvent) => event.preventDefault();
  return <form className="flex min-w-0 flex-col gap-4" onSubmit={submit} noValidate data-testid="requests-answer-form">
    <Field data-invalid={wrong ? true : undefined}>
      <FieldLabel htmlFor={`${ids}-note`}>Note to the customer (optional)</FieldLabel>
      <Textarea id={`${ids}-note`} ref={field} dir="auto" rows={3} className="max-h-[40dvh] min-h-20 max-w-prose" value={note} readOnly={busy !== undefined} onChange={(event) => onNote(event.target.value)}
        aria-invalid={wrong ? true : undefined} aria-describedby={`${ids}-hint ${ids}-count${wrong ? ` ${ids}-error` : ""}`} data-testid="requests-note-field" />
      <FieldDescription id={`${ids}-hint`} className="text-start wrap-anywhere">{request.customer_reads
        ? <><bdi translate="no">{request.customer}</bdi> reads your answer on the website's Overview.</>
        : <><bdi translate="no">{request.customer}</bdi> can no longer open this website in the panel, so it does not read your answer.</>} An answer changes nothing on the website: do that first.</FieldDescription>
      <div id={`${ids}-count`} className="text-xs text-muted-foreground tabular-nums">{noteCount(note, noteLimit)}</div>
      {wrong && <FieldError id={`${ids}-error`} data-testid="requests-note-error"><span className="sr-only">Error: </span>{wrong}</FieldError>}
    </Field>
    {canEmail
      ? <label className="flex max-w-prose items-start gap-2 text-sm"><Checkbox className="mt-0.5" checked={email} disabled={busy !== undefined} onCheckedChange={setEmail} data-testid="requests-email" />
        <span className="min-w-0 wrap-anywhere">Email <bdi translate="no">{request.email}</bdi> that there is an answer <span className="block text-muted-foreground">The email says whether it is done or declined. Your note stays in the panel.</span></span></label>
      : noEmail && <p className="max-w-prose text-sm text-muted-foreground wrap-anywhere" data-testid="requests-no-email">{noEmail}</p>}
    {failure}
    <div className="flex flex-wrap items-center gap-2">
      <BusyButton type="button" size="sm" busy={busy === "done"} busyLabel="Saving…" disabled={busy !== undefined} onClick={() => press("done")} data-testid="requests-done">Mark as done</BusyButton>
      <BusyButton type="button" variant="outline" size="sm" busy={busy === "declined"} busyLabel="Saving…" disabled={busy !== undefined} onClick={() => press("declined")} data-testid="requests-decline">Decline</BusyButton>
      <Button type="button" variant="ghost" size="sm" disabled={busy !== undefined} onClick={onCancel} data-testid="requests-cancel">Cancel</Button>
      <ChangeLink request={request} mine={mine} />
    </div>
  </form>;
}
