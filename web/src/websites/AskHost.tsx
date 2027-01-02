import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { ComponentProps, FormEvent } from "react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { StatusLight } from "@/components/ui/status-light";
import type { StatusTone } from "@/components/ui/status-light";
import { Textarea } from "@/components/ui/textarea";
import { CustomerRequestError, getWebsiteRequests, kindHint, kinds, kindWords, mostOpen, noPasswords, requestSendRoute, sendRequest, stateWords, textLimit, textProblem, websiteRequestsRoute, whatFailed, withdrawRequest } from "@/lib/customer-requests";
import type { RequestKind, RequestState, WebsiteRequest, WebsiteRequests } from "@/lib/customer-requests";
import { formatDateTime, formatRelative } from "@/lib/format";
import { noteCount } from "@/lib/website-note";
import { hostLabel, hostLabelStart, hostNameOf } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { BusyButton } from "@/websites/busy-button";
import { useAnnouncer, useChange, useRead } from "@/websites/state";
import { cn } from "cn";

// Ask your host: on a website's Overview a customer writes a short request
// about that website, sees the ones that wait and reads the last answers. A
// reseller's customer asks the reseller the same way, in the same words. An
// admin viewing as a customer reads what the customer reads and sends nothing
// in its name. The words, the checks and the requests are
// lib/customer-requests.ts; the server holds to the rules by itself.

const panel = "rounded-lg border border-border bg-card";

export const requestTone: Record<RequestState, StatusTone> = { open: "info", done: "success", declined: "neutral" };

export const ago = (at: string) => <time dateTime={at} title={formatDateTime(at)}>{formatRelative(at)}</time>;

// What a person wrote: text with its line breaks, in its own direction.
export function Words({ text, className, testId }: { text: string; className?: string; testId: string }) {
  return <span dir="auto" className={cn("block max-w-prose min-w-0 text-start whitespace-pre-line wrap-anywhere", className)} data-testid={testId}>{text}</span>;
}

export function AskHost({ accountId, domain }: { accountId: string; domain: string }) {
  const { viewer } = useShell();
  const allowed = viewer.restricted && viewer.can(websiteRequestsRoute);
  const load = useCallback((signal: AbortSignal) => getWebsiteRequests(accountId, { signal }), [accountId]);
  const { data, problem, loading, retry, replace } = useRead<WebsiteRequests>(undefined, load, whatFailed.read, allowed);
  if (!allowed) return null;
  if (problem && !data) return <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="ask-host-problem" />;
  // Nothing until it is known, and nothing where nobody would read it, except
  // what was asked before: the contact details beside it are the way then.
  if (!data || (!data.can_ask && data.items.length === 0)) return null;
  return <Requests accountId={accountId} domain={domain} list={data} problem={problem} onChanged={replace} reread={retry} reading={loading} />;
}

function Requests({ accountId, domain, list, problem, onChanged, reread, reading }: { accountId: string; domain: string; list: WebsiteRequests; problem?: ComponentProps<typeof ProblemAlert>["problem"]; onChanged: (list: WebsiteRequests) => void; reread: () => Promise<unknown>; reading: boolean }) {
  const ids = useId();
  const { viewer } = useShell();
  // Who reads it can be another than the contact details name.
  const hostName = hostNameOf({ name: list.host });
  const { text: said, announcer } = useAnnouncer();
  const change = useChange<"send" | "withdraw">(announcer);
  const [open, setOpen] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const csrf = viewer.session?.csrf_token ?? "";
  const viewing = Boolean(viewer.session?.view_as);
  const may = list.can_ask && !viewing && viewer.can(requestSendRoute);
  const waiting = list.items.filter((r) => r.state === "open").length;
  const full = waiting >= mostOpen;
  // The pressed button leaves with what it changed: the focus goes to the
  // section's name.
  const settle = () => heading.current?.focus({ preventScroll: true });
  const send = async (kind: RequestKind, words: string) => {
    if (await change.run("send", whatFailed.send, () => sendRequest(accountId, kind, words, csrf), (next) => { onChanged(next); return "Sent. The answer comes here."; })) { setOpen(false); settle(); }
  };
  // An answer that came meanwhile is shown by reading the requests again.
  const withdraw = async (request: WebsiteRequest) => {
    await change.run("withdraw", whatFailed.withdraw, () => withdrawRequest(accountId, request.id, csrf).catch((error: unknown) => {
      if (error instanceof CustomerRequestError && error.stale) void reread();
      throw error;
    }), (next) => { onChanged(next); return "Withdrawn. Your host no longer sees it."; });
    settle();
  };
  const failed = change.failed("withdraw");
  return <section id="ask-host" className={`${panel} flex scroll-mt-20 flex-col gap-4 p-4 md:p-5`} aria-labelledby={`${ids}-heading`} data-testid="ask-host">
    <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <div className="min-w-0 flex-1 basis-64">
        <h3 id={`${ids}-heading`} ref={heading} tabIndex={-1} className="outline-none">Ask your host</h3>
        <p className="mt-1 max-w-prose text-sm text-muted-foreground wrap-anywhere">For more disk space, more mailboxes, another PHP version or something else for <bdi translate="no">{domain}</bdi>. <bdi>{hostLabelStart(hostName)}</bdi> reads it and answers here.</p>
      </div>
      {may && !open && !full && <Button type="button" variant="outline" size="sm" onClick={() => { change.reset(); setOpen(true); }} data-testid="ask-host-open">Write a request</Button>}
    </div>
    <div aria-live="polite" className="sr-only">{said}</div>
    {viewing && <p className="max-w-prose text-sm text-foreground" data-testid="ask-host-viewing">You are viewing the panel as this customer, so you can read its requests and not send or withdraw one. Its host answers them on the page Requests.</p>}
    {!list.can_ask && !viewing && <p className="max-w-prose text-sm text-foreground" data-testid="ask-host-closed">Your host takes no requests here for now. To reach it, use its contact details.</p>}
    {may && full && !open && <p className="max-w-prose text-sm text-foreground" data-testid="ask-host-full">{mostOpen} requests are waiting, which is the most at a time for one website. Wait for an answer, or withdraw one you no longer need.</p>}
    {change.notice && <Alert variant="info" data-testid="ask-host-notice"><AlertDescription>{change.notice}</AlertDescription></Alert>}
    {open && may && <RequestForm busy={change.busy === "send"} problem={change.failed("send")} onSend={send} onCancel={() => { change.reset(); setOpen(false); settle(); }} />}
    {failed && <ProblemAlert problem={failed} testId="ask-host-withdraw-problem" />}
    {problem && <ProblemAlert problem={{ ...problem, next: `${problem.next} The list is from the last successful read.`.trim() }} onRetry={reread} retrying={reading} testId="ask-host-problem" />}
    {list.items.length > 0 && <ul role="list" aria-busy={reading} className="m-0 flex list-none flex-col divide-y divide-border border-t border-border p-0" data-testid="ask-host-list">
      {list.items.map((request) => <li key={request.id} className="flex flex-wrap items-start justify-between gap-x-6 gap-y-2 py-3 last:pb-0" data-testid="ask-host-request" data-state={request.state}>
        <div className="flex min-w-0 grow basis-64 flex-col gap-1 text-sm">
          <h4 className="text-sm font-medium">{kindWords[request.kind]}</h4>
          <StatusLight tone={requestTone[request.state]} label={stateWords[request.state]} />
          {request.text && <Words text={request.text} testId="ask-host-text" />}
          <span className="text-xs text-muted-foreground wrap-anywhere">Sent {ago(request.sent_at)} by <bdi translate="no">{request.sent_by}</bdi>{request.answered_at && <>, answered {ago(request.answered_at)}</>}</span>
          {request.note && <div className="mt-1 flex flex-col gap-1 rounded-lg bg-muted p-3">
            <span className="font-medium wrap-anywhere">Answer from <bdi>{hostLabel(hostName)}</bdi></span>
            <Words text={request.note} testId="ask-host-note" />
          </div>}
        </div>
        {may && request.state === "open" && <Button type="button" variant="outline" size="sm" disabled={change.busy !== undefined} onClick={() => void withdraw(request)} data-testid="ask-host-withdraw">Withdraw<span className="sr-only"> the request: {kindWords[request.kind]}</span></Button>}
      </li>)}
    </ul>}
  </section>;
}

function RequestForm({ busy, problem, onSend, onCancel }: { busy: boolean; problem: ReturnType<ReturnType<typeof useChange>["failed"]>; onSend: (kind: RequestKind, words: string) => Promise<void>; onCancel: () => void }) {
  const ids = useId();
  const [kind, setKind] = useState<RequestKind>("disk");
  const [words, setWords] = useState("");
  const [tried, setTried] = useState(false);
  const first = useRef<HTMLSelectElement>(null);
  const field = useRef<HTMLTextAreaElement>(null);
  useEffect(() => first.current?.focus(), []);
  const wrong = textProblem(kind, words);
  const shown = tried || words.trim() !== "" ? wrong : "";
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setTried(true);
    if (wrong) { field.current?.focus(); return; }
    void onSend(kind, words);
  };
  return <form className="flex min-w-0 flex-col gap-4" onSubmit={submit} noValidate data-testid="ask-host-form">
    <FieldGroup className="gap-4">
      <Field>
        <FieldLabel htmlFor={`${ids}-kind`}>What you need</FieldLabel>
        <NativeSelect id={`${ids}-kind`} ref={first} className="w-full max-w-sm" value={kind} disabled={busy} onChange={(event) => { setKind(event.target.value as RequestKind); setTried(false); }} data-testid="ask-host-kind">
          {kinds.map((k) => <NativeSelectOption key={k} value={k}>{kindWords[k]}</NativeSelectOption>)}
        </NativeSelect>
      </Field>
      <Field data-invalid={shown ? true : undefined}>
        <FieldLabel htmlFor={`${ids}-text`}>{kind === "other" ? "Your request" : "Your request (optional)"}</FieldLabel>
        <Textarea id={`${ids}-text`} ref={field} dir="auto" rows={4} className="max-h-[40dvh] min-h-24 max-w-prose" value={words} readOnly={busy} onChange={(event) => setWords(event.target.value)}
          aria-invalid={shown ? true : undefined} aria-describedby={`${ids}-hint ${ids}-count${shown ? ` ${ids}-error` : ""}`} data-testid="ask-host-field" />
        <FieldDescription id={`${ids}-hint`} className="text-start">{kindHint[kind]} {noPasswords}</FieldDescription>
        <div id={`${ids}-count`} className="text-xs text-muted-foreground tabular-nums">{noteCount(words, textLimit)}</div>
        {shown && <FieldError id={`${ids}-error`} data-testid="ask-host-error"><span className="sr-only">Error: </span>{shown}</FieldError>}
      </Field>
    </FieldGroup>
    {problem && <ProblemAlert problem={problem} testId="ask-host-send-problem" />}
    <div className="flex flex-wrap items-center gap-2">
      <BusyButton type="submit" size="sm" busy={busy} busyLabel="Sending…" data-testid="ask-host-send">Send request</BusyButton>
      <Button type="button" variant="outline" size="sm" disabled={busy} onClick={onCancel} data-testid="ask-host-cancel">Cancel</Button>
    </div>
  </form>;
}
