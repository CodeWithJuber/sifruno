import { useEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { InstallerSteps } from "@/components/command-line";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { emailSetUp, emailSetUpAgain } from "@/lib/dns-help";
import { formatBytes, formatDateTime, formatRelative } from "@/lib/format";
import { attemptsText, changeMailQueue, changeWords, deliveredText, getMailQueue, hackedSteps, MailQueueError, mailQueueRoute, messagesText, moreRecipients, ownerAddress, ownerText, pageCount, pageTicked, queueSearch, queueText, queueView, reasons, removeQuestion, removeWords, senderCount, senderName, shownPage, standsOut, stillTicked, technicalText, tickAllText, whatFailed } from "@/lib/mail-queue";
import type { MailQueue, QueueAction, QueueMessage, QueueOwner, QueueSender } from "@/lib/mail-queue";
import { useShell } from "@/shell/context";
import { BusyButton } from "@/websites/busy-button";
import { TickBox } from "@/websites/SeveralWebsites";
import { useAnnouncer, useChange, useRead } from "@/websites/state";
import { linkButton, useAddressFilter } from "@/WebsitesPage";

// Mail queue: the messages that wait to leave this server. Who sends most
// stands on top, so an admin finds a mailbox someone else got into; then
// each message with the reason it is still here. The words and the requests
// are lib/mail-queue.ts.

const panel = "rounded-lg border border-border bg-card";

export function MailQueuePage() {
  const { viewer } = useShell();
  const allowed = viewer.can(mailQueueRoute);
  const [view, setView] = useAddressFilter(queueView, queueSearch);
  // The mail server was set up before the panel had this page: a state of
  // the server, not a failure.
  const [old, setOld] = useState(false);
  const read = useRead<MailQueue>("mail-queue", (signal) => getMailQueue(view, { signal }).then((queue) => { setOld(false); return queue; }, (error: unknown) => {
    setOld(error instanceof MailQueueError && error.old);
    throw error;
  }), whatFailed.read, allowed);
  const { data, problem, loading, retry } = read;
  // Another sender or page is another question: ask it.
  const asked = JSON.stringify(view);
  const answered = useRef(asked);
  useEffect(() => {
    if (answered.current === asked) return;
    answered.current = asked;
    void retry();
  }, [asked, retry]);
  // The last messages of the last page were removed: show the page before it.
  const last = data && pageCount(data);
  useEffect(() => {
    if (data && !loading && data.messages.length === 0 && data.matching > 0 && last && view.page > last) setView({ ...view, page: last });
  }, [data, last, loading, setView, view]);
  if (!allowed) return null;
  return <div className="flex w-full flex-col gap-6" data-testid="mail-queue-page">
    {old && <Alert variant="info" data-testid="mail-queue-old">
      <AlertTitle>This server's mail server has no mail queue page yet</AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-2">
        <div>It was set up before Sifruno had this page, so the panel may not look at the queue. Mailboxes and mail work as before.</div>
        <InstallerSteps step={emailSetUpAgain} testId="mail-queue-again" className="text-foreground" />
      </AlertDescription>
    </Alert>}
    {problem && !old && <ProblemAlert problem={data ? { ...problem, next: `${problem.next} The list is from the last successful read.`.trim() } : problem} onRetry={retry} retrying={loading} testId="mail-queue-problem" />}
    {!data && !problem && <div role="status" aria-label="Reading the mail queue…" className="flex flex-col gap-3" data-testid="mail-queue-loading"><Skeleton className="h-6 w-64" /><Skeleton className="h-32" /><Skeleton className="h-64" /></div>}
    {data && !old && (!data.available
      ? <Alert variant="info" data-testid="mail-queue-off">
        <AlertTitle>This server does not host email</AlertTitle>
        <AlertDescription className="flex min-w-0 flex-col gap-2">
          <div>No mail server runs here, so no message waits to leave it.</div>
          <InstallerSteps step={emailSetUp} testId="mail-queue-install" className="text-foreground" />
        </AlertDescription>
      </Alert>
      : data.total === 0 && !view.sender
        ? <Empty className={panel} data-testid="mail-queue-empty">
          <EmptyHeader>
            <EmptyTitle level={2}>No message is waiting</EmptyTitle>
            <EmptyDescription>Everything sent from this server has been delivered or returned. A message that another server does not take at once is listed here until it does.</EmptyDescription>
          </EmptyHeader>
        </Empty>
        : <Queue queue={data} sender={view.sender} reading={loading} onSender={(sender) => setView({ sender, page: 1 })} onPage={(page) => setView({ ...view, page })} reread={retry} />)}
  </div>;
}

interface Asked { action: QueueAction; ids: string[]; sender: string }

function Queue({ queue, sender, reading, onSender, onPage, reread }: { queue: MailQueue; sender: string; reading: boolean; onSender: (sender: string) => void; onPage: (page: number) => void; reread: () => Promise<unknown> }) {
  const { viewer } = useShell();
  const { text, announcer } = useAnnouncer();
  const change = useChange<QueueAction>(announcer);
  const [ticked, setTicked] = useState<ReadonlySet<string>>(new Set());
  const [asked, setAsked] = useState<Asked>();
  const heading = useRef<HTMLHeadingElement>(null);
  const csrf = viewer.session?.csrf_token ?? "";
  const chosen = stillTicked(ticked, queue);
  const run = async (what: Asked) => {
    const done = await change.run(what.action, whatFailed[what.action], () => changeMailQueue(what.action, what.ids, csrf), (result) => changeWords(what.action, result));
    if (done) { setAsked(undefined); setTicked(new Set()); }
    await reread();
  };
  const ask = (action: QueueAction, ids: string[], from = "") => {
    change.reset();
    const next = { action, ids, sender: from };
    if (action === "remove") setAsked(next); else void run(next);
  };
  const show = (next: string) => { setTicked(new Set()); onSender(next); heading.current?.scrollIntoView({ block: "start" }); heading.current?.focus({ preventScroll: true }); };
  const tick = (ids: readonly string[], on: boolean) => setTicked((now) => {
    const next = new Set(now);
    for (const id of ids) if (on) next.add(id); else next.delete(id);
    return next;
  });
  const working = change.busy !== undefined;
  const failed = change.failed("retry");
  return <>
    <p className="text-sm tabular-nums" role="status" data-testid="mail-queue-count">{queueText(queue)}</p>
    {queue.senders.length > 0 && <Senders queue={queue} sender={sender} onSender={show} />}
    <section aria-labelledby="mail-queue-messages" className="flex min-w-0 flex-col gap-3">
      <div className="scroll-mt-20 outline-none" ref={heading} tabIndex={-1}>
        <SectionHeader id="mail-queue-messages" title={sender ? <>Messages from <bdi translate="no">{senderName(sender)}</bdi></> : "Waiting messages"}
          actions={sender && <Button type="button" variant="outline" size="sm" onClick={() => show("")} data-testid="mail-queue-all">Show every sender</Button>}>
          The longest waiting first. Subjects and texts are never shown here.
        </SectionHeader>
      </div>
      <div aria-live="polite" className="sr-only">{text}</div>
      {change.notice && !working && <Alert variant="info" data-testid="mail-queue-notice"><AlertDescription>{change.notice}</AlertDescription></Alert>}
      {failed && <ProblemAlert problem={failed} onRetry={reread} retrying={reading} retryLabel="Read the queue again" testId="mail-queue-retry-problem" />}
      {queue.messages.length === 0
        ? <Empty className={panel} data-testid="mail-queue-none">
          <EmptyHeader>
            <EmptyTitle level={3}>{sender ? "No message of this sender is waiting" : "No message is waiting"}</EmptyTitle>
            {sender && <EmptyDescription>It was delivered, returned or removed.</EmptyDescription>}
          </EmptyHeader>
        </Empty>
        : <>
          <Bar queue={queue} sender={sender} chosen={chosen} working={working} busy={change.busy} tick={tick} clear={() => setTicked(new Set())} ask={(action) => ask(action, chosen, sender)} />
          <ul role="list" aria-busy={reading} className={`${panel} divide-y divide-border`} data-testid="mail-queue-list">
            {queue.messages.map((message) => <Message key={message.id} message={message} ticked={ticked.has(message.id)} onTick={(on) => tick([message.id], on)} disabled={working} ask={(action) => ask(action, [message.id], message.sender)} />)}
          </ul>
          <Pages queue={queue} reading={reading} onPage={(page) => { onPage(page); heading.current?.scrollIntoView({ block: "start" }); }} />
        </>}
    </section>
    <RemoveDialog asked={asked} change={change} onClose={() => setAsked(undefined)} onRemove={() => asked && void run(asked)} />
  </>;
}

const ago = (at: string) => <time dateTime={at} title={formatDateTime(at)}>{formatRelative(at)}</time>;

function Owner({ owner }: { owner: QueueOwner }) {
  const address = ownerAddress(owner);
  return <span className="text-sm text-muted-foreground wrap-anywhere">{ownerText(owner)}{address && <> <bdi translate="no">{address}</bdi></>}</span>;
}

function Senders({ queue, sender, onSender }: { queue: MailQueue; sender: string; onSender: (sender: string) => void }) {
  const loud = queue.senders.some((s) => standsOut(s, queue));
  return <section aria-labelledby="mail-queue-senders" className="flex min-w-0 flex-col gap-3">
    <SectionHeader id="mail-queue-senders" title="Who sends most">
      A mailbox that suddenly has many messages here may be used by someone who found out its password.
    </SectionHeader>
    <ol role="list" className={`${panel} divide-y divide-border`} data-testid="mail-queue-senders">
      {queue.senders.map((s) => <Sender key={s.sender} line={s} loud={standsOut(s, queue)} chosen={s.sender === sender} onSender={onSender} />)}
    </ol>
    <Disclosure label="If a mailbox sends what its owner did not write" open={loud || undefined} testId="mail-queue-hacked">
      <ol className="list-decimal space-y-1 ps-5">{hackedSteps.map((step) => <li key={step}>{step}</li>)}</ol>
    </Disclosure>
  </section>;
}

function Sender({ line, loud, chosen, onSender }: { line: QueueSender; loud: boolean; chosen: boolean; onSender: (sender: string) => void }) {
  const name = senderName(line.sender);
  return <li className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 px-4 py-3" data-testid="mail-queue-sender" data-sender={line.sender}>
    <div className="flex min-w-0 grow basis-72 flex-col gap-0.5">
      <bdi translate={line.sender === "<>" ? undefined : "no"} className="self-start text-sm font-medium wrap-anywhere">{name}</bdi>
      <Owner owner={line.owner} />
      <span className="text-sm tabular-nums">{senderCount(line)}, {formatBytes(line.bytes)}, the first {ago(line.oldest)}</span>
      {loud && <StatusLight tone="warning" label="Half of the queue or more is from this mailbox" />}
    </div>
    <div className="flex flex-wrap items-center gap-2">
      {!chosen && <Button type="button" variant="outline" size="sm" onClick={() => onSender(line.sender)} data-testid="mail-queue-only">Show its messages<span className="sr-only">: {name}</span></Button>}
      <EmailLink owner={line.owner} />
    </div>
  </li>;
}

// Where sending can be stopped with what there is: the mailbox's password,
// the forwarder, or the whole website.
function EmailLink({ owner, quiet }: { owner: QueueOwner; quiet?: boolean }) {
  if (!owner.account_id) return null;
  return <Link to="/websites/sites/$accountId/email" params={{ accountId: owner.account_id }} className={linkButton(quiet ? "ghost" : "outline", "", "sm")} data-testid="mail-queue-email">Open Email<span className="sr-only"> of <bdi translate="no">{owner.website}</bdi></span></Link>;
}

function Bar({ queue, sender, chosen, working, busy, tick, clear, ask }: { queue: MailQueue; sender: string; chosen: string[]; working: boolean; busy?: QueueAction; tick: (ids: readonly string[], on: boolean) => void; clear: () => void; ask: (action: QueueAction) => void }) {
  const page = pageTicked(chosen, queue.messages);
  const more = tickAllText(chosen, queue, sender);
  return <div className={`flex min-h-12 flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-border bg-card px-4 py-2 ${chosen.length ? "sticky top-16 z-10 shadow-md md:top-2" : ""}`} data-testid="mail-queue-bar">
    <span className="flex items-center gap-3 text-sm">
      <TickBox label="Tick every message on this page" checked={page === "all"} some={page === "some"} onChange={(on) => on ? tick(queue.messages.map((m) => m.id), true) : clear()} testId="mail-queue-tick-page" />
      <span className="tabular-nums" role="status" data-testid="mail-queue-ticked">{chosen.length ? `${messagesText(chosen.length)} ticked` : "Tick messages to try or remove several at once"}</span>
    </span>
    {more && <Button type="button" variant="ghost" size="sm" disabled={working} onClick={() => tick(queue.ids, true)} data-testid="mail-queue-tick-all">{more}</Button>}
    {chosen.length > 0 && <div className="flex flex-wrap items-center gap-2 sm:ms-auto">
      <BusyButton type="button" variant="outline" size="sm" busy={busy === "retry"} busyLabel="Trying…" disabled={working} onClick={() => ask("retry")} data-testid="mail-queue-retry-ticked">Try now</BusyButton>
      <Button type="button" variant="outline" size="sm" className="text-destructive" disabled={working} onClick={() => ask("remove")} data-testid="mail-queue-remove-ticked">Remove…</Button>
    </div>}
  </div>;
}

function Message({ message, ticked, onTick, disabled, ask }: { message: QueueMessage; ticked: boolean; onTick: (on: boolean) => void; disabled: boolean; ask: (action: QueueAction) => void }) {
  const why = reasons(message);
  const name = senderName(message.sender);
  const to = message.to.map((r) => r.address).join(", ");
  const words = `the message from ${name}${to ? ` to ${message.to[0].address}` : ""}`;
  const delivered = deliveredText(message), more = moreRecipients(message);
  return <li className={`flex gap-3 px-4 py-3 ${ticked ? "bg-secondary" : ""}`} data-testid="mail-queue-message" data-id={message.id}>
    <span className="pt-0.5"><TickBox label={`Tick ${words}`} checked={ticked} onChange={onTick} testId="mail-queue-tick" /></span>
    <div className="flex min-w-0 grow flex-col gap-2">
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-x-4 gap-y-2">
        <div className="flex min-w-0 grow basis-72 flex-col gap-1 text-sm">
          <dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5">
            <dt className="text-muted-foreground">From</dt>
            <dd className="min-w-0 font-medium wrap-anywhere"><bdi translate={message.sender === "<>" ? undefined : "no"}>{name}</bdi></dd>
            <dt className="text-muted-foreground">To</dt>
            <dd className="min-w-0 wrap-anywhere" data-testid="mail-queue-to"><bdi translate="no">{to || "–"}</bdi>{more && <span className="text-muted-foreground"> {more}</span>}</dd>
          </dl>
          <Owner owner={message.owner} />
        </div>
        <div className="flex flex-wrap items-center gap-1">
          <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => ask("retry")} data-testid="mail-queue-retry">Try now<span className="sr-only">: {words}</span></Button>
          <Button type="button" variant="ghost" size="sm" className="text-destructive" disabled={disabled} onClick={() => ask("remove")} data-testid="mail-queue-remove">Remove…<span className="sr-only"> {words}</span></Button>
          <EmailLink owner={message.owner} quiet />
        </div>
      </div>
      <ul role="list" className="flex max-w-prose flex-col gap-1 text-sm" data-testid="mail-queue-why">
        {why.map((reason) => <li key={`${reason.gaveUp}${reason.text}`}>{message.to.length > 1 && why.length > 1 && <span className="text-muted-foreground">{reason.recipients === 1 ? "1 address: " : `${reason.recipients} addresses: `}</span>}{reason.text}{reason.gaveUp && " It is not tried again."}</li>)}
        {delivered && <li className="text-muted-foreground">{delivered}</li>}
      </ul>
      <p className="flex flex-wrap gap-x-4 gap-y-0.5 text-xs text-muted-foreground tabular-nums">
        <span>Waiting since {formatDateTime(message.since, "auto")} ({ago(message.since)})</span>
        <span>{attemptsText(message.attempts)}</span>
        {message.next_try && <span>Next try {ago(message.next_try)}</span>}
        <span>{formatBytes(message.bytes)}</span>
      </p>
      <Disclosure label="Technical details" technical>{technicalText(message)}</Disclosure>
    </div>
  </li>;
}

function Pages({ queue, reading, onPage }: { queue: MailQueue; reading: boolean; onPage: (page: number) => void }) {
  const pages = pageCount(queue), page = shownPage(queue);
  if (pages <= 1) return null;
  return <nav className="flex flex-wrap items-center justify-between gap-3 text-sm text-muted-foreground" aria-label="Pages of the mail queue" data-testid="mail-queue-pages">
    <span className="tabular-nums">{(queue.offset + 1).toLocaleString(globalThis.panelLocale)}–{(queue.offset + queue.messages.length).toLocaleString(globalThis.panelLocale)} of {queue.matching.toLocaleString(globalThis.panelLocale)}</span>
    <span className="flex items-center gap-2">
      <Button size="sm" variant="outline" disabled={page <= 1 || reading} focusableWhenDisabled onClick={() => onPage(page - 1)} data-testid="mail-queue-previous">Previous<span className="sr-only"> page</span></Button>
      <span className="tabular-nums">{page} / {pages}</span>
      <Button size="sm" variant="outline" disabled={page >= pages || reading} focusableWhenDisabled onClick={() => onPage(page + 1)} data-testid="mail-queue-next">Next<span className="sr-only"> page</span></Button>
    </span>
  </nav>;
}

function RemoveDialog({ asked, change, onClose, onRemove }: { asked?: Asked; change: ReturnType<typeof useChange<QueueAction>>; onClose: () => void; onRemove: () => void }) {
  const cancel = useRef<HTMLButtonElement>(null);
  const working = change.busy === "remove";
  const problem = change.failed("remove");
  return <Dialog open={asked !== undefined} onOpenChange={(open) => { if (!open && !working) onClose(); }}>
    {asked && <DialogContent className="sm:max-w-md" showCloseButton={false} initialFocus={cancel} data-testid="mail-queue-confirm">
      <DialogHeader>
        <DialogTitle>{removeQuestion(asked.ids.length)}</DialogTitle>
        <DialogDescription>{removeWords(asked.ids.length)}</DialogDescription>
      </DialogHeader>
      {asked.sender && <p className="text-sm">From <bdi translate={asked.sender === "<>" ? undefined : "no"} className="font-medium wrap-anywhere">{senderName(asked.sender)}</bdi></p>}
      {problem && <ProblemAlert problem={problem} testId="mail-queue-remove-problem" />}
      <DialogFooter>
        <DialogClose ref={cancel} render={<Button type="button" variant="outline" />} disabled={working} data-testid="mail-queue-cancel">{problem ? "Close" : "Keep"}</DialogClose>
        <BusyButton type="button" variant="destructive" busy={working} busyLabel="Removing…" onClick={onRemove} data-testid="mail-queue-confirm-remove">{problem ? "Try again" : asked.ids.length === 1 ? "Remove message" : `Remove ${messagesText(asked.ids.length)}`}</BusyButton>
      </DialogFooter>
    </DialogContent>}
  </Dialog>;
}
