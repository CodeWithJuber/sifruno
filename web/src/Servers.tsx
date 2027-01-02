import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { CircleAlert, CircleCheck, ExternalLink, Hourglass, LoaderCircle, Plus, Search, Server, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { PageActions } from "@/components/page-actions";
import { ProblemAlert } from "@/components/problem-alert";
import { RowGroup, RowItem, RowMenu } from "@/components/row-menu";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { formatBytes, formatNumber } from "@/lib/format";
import { addServer, changeLead, changeServer, dismissChange, hostOf, missingFrom, needingAttention, offerWords, percent, problems, readRoute, readServers, reasonLabel, removeServer, searchRows, serverName, thisName, waiting, websiteRows, whatFailed } from "@/lib/servers-api";
import type { Change, Field as FieldName, Managed, Other, Reading, Readings, Row, Said, Space, Values } from "@/lib/servers-api";
import { CreateForm, JobView, LostView, ManageForm, StateForm, StopManageForm } from "@/ServersManage";
import { useShell } from "@/shell/context";
import { BusyButton } from "@/websites/busy-button";
import { useChange, useRead } from "@/websites/state";

// Servers: one list of this server and the other Sifruno servers an admin
// added, what each of them runs, and one list of all their websites. "Open"
// and each website lead to that server's own panel, where the person signs in
// as usual. With a second token an admin also changes websites there
// (ServersManage.tsx). The other servers' words are shown as text, never as
// markup.

// One server's row in the list; its readings line up from row to row.
const row = "flex min-w-0 flex-col gap-3 py-4";
const spinner = <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />;
// The most websites listed at once; the search finds the rest.
const shownRows = 100;
// A note's look, by how it ended.
const tones = { failed: { variant: "destructive", icon: CircleAlert }, unsure: { variant: "warning", icon: TriangleAlert }, success: { variant: "success", icon: CircleCheck } } as const;

type ServerView = "change" | "remove" | "manage" | "stop" | "create";
type DialogState = { view: "add" } | { view: ServerView; server: Other } | { view: "asked"; server: Other; change: Change } | { view: "state"; site: Managed };

export function Servers() {
  const { viewer, setOtherServers } = useShell();
  const allowed = viewer.can(readRoute);
  const read = useRead<Readings>("servers", (signal) => readServers({ signal }), whatFailed.read, allowed);
  const [dialog, setDialog] = useState<DialogState>();
  const [said, setSaid] = useState<Said>();
  const data = read.data;
  // The menu lists Servers once there is another one.
  const others = data?.others.length;
  useEffect(() => { if (others !== undefined) setOtherServers(others); }, [others, setOtherServers]);

  // A change that was closed while its answer is waited for: the page asks this
  // server how it ended, again some time after each read, also a failed one.
  const wait = !dialog && data?.others.some((o) => o.changes.some(waiting));
  const { retry, loading } = read;
  useEffect(() => {
    if (!wait || loading) return;
    const timer = window.setTimeout(() => void retry(), 5000);
    return () => window.clearTimeout(timer);
  }, [wait, loading, retry]);

  if (!allowed) return null;
  const tone = tones[said?.tone ?? "success"];
  const open = (next: DialogState) => { setSaid(undefined); setDialog(next); };
  const done = (message: Said) => { setDialog(undefined); setSaid(message); void read.retry(); };
  // A dialog about a website can be closed while that server is at work: the
  // list is read again, so it says what was asked for.
  const close = () => {
    if (dialog?.view === "state" || dialog?.view === "create" || dialog?.view === "asked") void read.retry();
    setDialog(undefined);
  };
  return <div className="flex w-full flex-col gap-6" data-testid="servers">
    <PageActions><Button onClick={() => open({ view: "add" })} disabled={!data} data-testid="add-server"><Plus aria-hidden="true" data-icon="inline-start" />Add a server</Button></PageActions>
    <div role="status" className="empty:sr-only" data-testid="servers-notice">{said && <Alert variant={tone.variant} role={undefined} data-tone={said.tone ?? "success"}>
      <tone.icon aria-hidden="true" /><AlertTitle className="wrap-anywhere">{said.done}</AlertTitle>{said.more && <AlertDescription className="wrap-anywhere">{said.more}</AlertDescription>}
    </Alert>}</div>
    {read.problem && <ProblemAlert problem={read.problem} onRetry={read.retry} retrying={read.loading} testId="servers-problem" />}
    {!data && !read.problem && <div role="status" aria-label="Asking the servers…" className="flex flex-col gap-3"><Skeleton className="h-28" /><Skeleton className="h-28" /></div>}
    {data?.manage_problem && <ProblemAlert testId="servers-manage-unread" problem={{ what: "Websites on other servers cannot be managed now", why: "The file with the tokens for it could not be read, so none of them is used. Removing a server and changing the address of one wait too. Looking at the servers works as before.", next: "Move the file named under Technical details out of the way, then save those tokens again.", technical: data.manage_problem, status: 0 }} />}
    {data && <>
      <ul role="list" className="@container min-w-0 divide-y divide-border rounded-lg border border-border bg-card px-4 md:px-6" aria-label="Servers">
        <li className="min-w-0"><ThisServer reading={data.this} /></li>
        {data.others.map((o) => <li key={o.id} className="min-w-0"><OtherServer server={o} onOpen={(view) => open({ view, server: o })} onAsked={(change) => open({ view: "asked", server: o, change })} onDismissed={read.retry} /></li>)}
      </ul>
      {data.others.length === 0 && <AddHint />}
      <Websites readings={data} onState={(site) => open({ view: "state", site })} />
    </>}
    <Dialog open={dialog !== undefined} onOpenChange={(next) => { if (!next) close(); }}>
      {dialog && data && <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg">
        <DialogView dialog={dialog} revision={data.revision} onDone={done} onCancel={close} onAsked={() => void read.retry()} />
      </DialogContent>}
    </Dialog>
  </div>;
}

function DialogView({ dialog, revision, onDone, onCancel, onAsked }: { dialog: DialogState; revision: number; onDone: (message: Said) => void; onCancel: () => void; onAsked: () => void }) {
  const ends = { onDone, onCancel };
  switch (dialog.view) {
    case "add": return <ServerForm revision={revision} {...ends} />;
    case "change": return <ServerForm server={dialog.server} revision={revision} {...ends} />;
    case "remove": return <RemoveForm server={dialog.server} revision={revision} {...ends} />;
    case "manage": return <ManageForm server={dialog.server} revision={revision} {...ends} />;
    case "stop": return <StopManageForm server={dialog.server} revision={revision} {...ends} />;
    case "create": return <CreateForm server={dialog.server} onAsked={onAsked} {...ends} />;
    case "asked": {
      const { server, change } = dialog;
      if (change.job_id) return <JobView server={server} jobId={change.job_id} domain={change.domain} {...ends} />;
      if (!change.website_id) return <LostView server={server} domain={change.domain} detail={change.detail} {...ends} />;
      return <StateForm site={{ server: server.id, serverName: serverName(server), address: server.address, id: change.website_id, domain: change.domain }}
        lost={{ wanted: change.kind === "suspend" ? "suspended" : "active", detail: change.detail }} {...ends} />;
    }
    case "state": return <StateForm site={dialog.site} {...ends} />;
  }
}

function AddHint() {
  return <Empty className="border border-border bg-card" data-testid="servers-none">
    <EmptyHeader>
      <EmptyTitle>No other server yet</EmptyTitle>
      <EmptyDescription>On the other server, open API tokens and create a token with <strong className="font-medium text-foreground">Look only</strong> access. Then press Add a server here and paste it.</EmptyDescription>
    </EmptyHeader>
  </Empty>;
}

function Numbers({ reading }: { reading: Reading }) {
  const space = (s: Space | undefined) => s ? `${formatBytes(s.used_bytes)} of ${formatBytes(s.total_bytes)} (${percent(s)}%)` : "Not measured";
  const needing = needingAttention(reading);
  const cell = "flex min-w-0 flex-col";
  const term = "text-xs text-muted-foreground";
  return <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm @2xl:grid-cols-4">
    <div className={cell}><dt className={term}>Version</dt>
      <dd className="flex min-w-0 flex-wrap items-center gap-x-2"><bdi translate="no" className="wrap-anywhere">{reading.version}</bdi>
        {reading.update === "available" && <Badge variant="warning" data-testid="server-update">Update waiting</Badge>}
        {reading.update === "unknown" && <span className="text-muted-foreground">Updates not checked</span>}</dd></div>
    <div className={cell}><dt className={term}>Disk</dt><dd className="tabular-nums"><bdi>{space(reading.disk)}</bdi></dd></div>
    <div className={cell}><dt className={term}>Memory</dt><dd className="tabular-nums"><bdi>{space(reading.memory)}</bdi></dd></div>
    <div className={cell}><dt className={term}>Websites</dt>
      <dd data-testid="server-websites">{reading.websites_known
        ? <>{formatNumber(reading.website_count)}{needing > 0 && <span className="text-warning">, {formatNumber(needing)} need{needing === 1 ? "s" : ""} attention</span>}</>
        : "Could not be listed"}</dd></div>
    <div className={`${cell} col-span-full`}><dt className={term}>What it runs</dt><dd><Offered reading={reading} /></dd></div>
  </dl>;
}

// The parts a server really offers, as that server read them from what runs
// there.
function Offered({ reading }: { reading: Reading }) {
  const { on, stopped, unknown } = offerWords(reading);
  return <span className="flex min-w-0 flex-wrap items-center gap-1 pt-0.5" data-testid="server-offers">
    {on.map((part) => <Badge key={part} variant="secondary">{part}</Badge>)}
    {stopped.map((part) => <Badge key={part} variant="warning">{part}: stopped</Badge>)}
    {unknown && <span className="text-muted-foreground">{unknown}</span>}
    {!on.length && !stopped.length && !unknown && <span className="text-muted-foreground">No websites, email or DNS</span>}
  </span>;
}

function ThisServer({ reading }: { reading: Reading }) {
  return <article className={row} data-testid="server-card" data-this="true">
    <div className="flex min-w-0 flex-wrap items-start justify-between gap-x-4 gap-y-2">
      <div className="flex min-w-0 flex-col gap-1">
        <h2 className="flex min-w-0 flex-wrap items-center gap-2 text-base"><bdi translate="no" className="wrap-anywhere">{thisName(reading)}</bdi><Badge variant="secondary">This server</Badge></h2>
        <bdi dir="ltr" translate="no" className="text-sm wrap-anywhere text-muted-foreground">{window.location.origin}</bdi>
      </div>
      <StatusLight tone="success" label="Answering" />
    </div>
    <Numbers reading={reading} />
  </article>;
}

// A change that is not known to be done: it was asked for, failed, or nobody
// knows. onLeave takes the focus when the note goes away with it.
function AskedChange({ server, change, onAsked, onDismissed, onLeave }: { server: Other; change: Change; onAsked: (change: Change) => void; onDismissed: () => Promise<unknown>; onLeave: () => void }) {
  const note = useRef<HTMLDivElement>(null);
  const csrf = useShell().viewer.session?.csrf_token ?? "";
  const dismissal = useChange<"dismiss">();
  const failed = dismissal.failed("dismiss");
  const going = change.state === "going";
  const Icon = going ? Hourglass : TriangleAlert;
  const dismiss = async () => {
    await dismissChange(server.id, change.id, csrf);
    // Not when the person went somewhere else meanwhile.
    if (note.current?.contains(document.activeElement)) onLeave();
    await onDismissed();
  };
  return <div ref={note} className="flex min-w-0 flex-col gap-2 text-sm" data-testid="server-asked" data-kind={change.kind} data-state={change.state}>
    <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
      <span className="flex min-w-0 items-center gap-2"><Icon className={`size-4 shrink-0 ${going ? "text-muted-foreground" : "text-warning"}`} aria-hidden="true" />
        <span className="min-w-0 wrap-anywhere">{changeLead(change)} <bdi translate="no">{change.domain}</bdi></span></span>
      {change.job_id && <Button variant="outline" size="sm" onClick={() => onAsked(change)} data-testid="server-asked-open">See how far it is</Button>}
      {change.state === "unknown" && <Button variant="outline" size="sm" onClick={() => onAsked(change)} data-testid="server-asked-open">{change.kind === "create" ? "Look for it there" : "Look at it there"}</Button>}
      {!waiting(change) && <BusyButton type="button" variant="ghost" size="sm" busy={Boolean(dismissal.busy)} busyLabel="Dismissing…" data-testid="server-asked-dismiss"
        onClick={() => void dismissal.run("dismiss", whatFailed.dismiss, dismiss, () => "")}>Dismiss<span className="sr-only"> the note about {change.domain}</span></BusyButton>}
    </div>
    {change.state === "failed" && change.detail && <div className="max-w-prose wrap-anywhere text-muted-foreground">{change.detail}</div>}
    {failed && <ProblemAlert problem={failed} testId="server-asked-problem" />}
  </div>;
}

function OtherServer({ server, onOpen, onAsked, onDismissed }: { server: Other; onOpen: (view: ServerView) => void; onAsked: (change: Change) => void; onDismissed: () => Promise<unknown> }) {
  const name = serverName(server);
  const reading = server.reading;
  const heading = useRef<HTMLHeadingElement>(null);
  return <article className={row} data-testid="server-card" data-address={server.address}>
    <div className="flex min-w-0 flex-wrap items-start justify-between gap-x-4 gap-y-2">
      <div className="flex min-w-0 flex-col gap-1">
        <h2 ref={heading} tabIndex={-1} className="min-w-0 text-base"><bdi translate="no" className="wrap-anywhere">{name}</bdi></h2>
        <bdi dir="ltr" translate="no" className="text-sm wrap-anywhere text-muted-foreground">{server.address}</bdi>
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <StatusLight tone={reading ? "success" : "danger"} label={reading ? "Answering" : "Not shown"} at={server.asked_at} lead="asked" />
        {/* Together, so a narrow screen does not leave the menu on a line of its own. */}
        <span className="flex items-center gap-2"><Button variant="outline" size="sm" nativeButton={false} render={<a href={`${server.address}/`} target="_blank" rel="noopener noreferrer" />} data-testid="server-open">
          Open<ExternalLink className="rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> the panel of {name}, in a new tab</span>
        </Button>
        <RowMenu label={`More for ${name}`} testId="server-actions">
          <RowGroup label="Websites there">
            {server.manage && <RowItem onClick={() => onOpen("create")} testId="server-create">New WordPress website</RowItem>}
            <RowItem onClick={() => onOpen("manage")} testId="server-manage">{server.manage ? "Replace the token for managing" : "Manage websites there"}</RowItem>
            {server.manage && <RowItem onClick={() => onOpen("stop")} testId="server-unmanage">Stop managing websites there</RowItem>}
          </RowGroup>
          <RowGroup label="This list">
            <RowItem onClick={() => onOpen("change")} testId="server-change">Change name, address or token</RowItem>
            <RowItem onClick={() => onOpen("remove")} danger testId="server-remove">Remove from this list</RowItem>
          </RowGroup>
        </RowMenu></span>
      </div>
    </div>
    {reading && <Numbers reading={reading} />}
    <div className="text-sm text-muted-foreground" data-testid="server-access" data-manage={server.manage}>{server.manage
      ? "From here you can look at it, and suspend, resume and make websites there."
      : "From here you can only look at it."}</div>
    {server.changes.map((change) => <AskedChange key={change.id} server={server} change={change} onAsked={onAsked} onDismissed={onDismissed} onLeave={() => heading.current?.focus()} />)}
    {server.problem && <ProblemAlert problem={{ ...server.problem, status: 0 }} testId="server-problem" />}
  </article>;
}

function Websites({ readings, onState }: { readings: Readings; onState: (site: Managed) => void }) {
  const id = useId();
  const [typed, setTyped] = useState("");
  const all = websiteRows(readings);
  const found = searchRows(all, typed);
  const missing = missingFrom(readings);
  const managing = readings.others.some((o) => o.manage);
  return <section aria-labelledby={`${id}-heading`} className="@container flex min-w-0 flex-col gap-3" data-testid="all-websites">
    <h2 id={`${id}-heading`}>All websites</h2>
    {managing && <p className="max-w-prose text-sm text-muted-foreground" data-testid="servers-manage-note">Suspend or resume a website of another server from its menu here. To delete one, open that server's own panel.</p>}
    <div className="relative max-w-md">
      <Search className="pointer-events-none absolute inset-y-0 start-3 my-auto size-4 text-muted-foreground" aria-hidden="true" />
      <Input id={`${id}-search`} type="search" className="ps-9" aria-label="Search by domain" placeholder="Domain…" autoComplete="off" spellCheck={false} value={typed} onChange={(event) => setTyped(event.target.value)} data-testid="servers-search" />
    </div>
    <p role="status" className="text-sm text-muted-foreground" data-testid="servers-found">
      {found.length > shownRows ? `Showing ${shownRows} of ${formatNumber(found.length)} websites. Search to find the rest.` : `${formatNumber(found.length)} ${found.length === 1 ? "website" : "websites"}`}
    </p>
    {missing.length > 0 && <p className="text-sm text-warning" data-testid="servers-missing">The list is not complete: it does not hold every website of <bdi translate="no">{missing.join(", ")}</bdi>.</p>}
    {found.length > 0 && <div className="rounded-lg border border-border bg-card px-4 md:px-6"><table className="w-full text-sm @max-xl:block" aria-labelledby={`${id}-heading`}>
      <thead className="@max-xl:hidden">
        <tr className="border-b border-border text-xs text-muted-foreground">
          <th scope="col" className="h-10 pe-3 text-start font-medium">Domain</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Server</th>
          <th scope="col" className="h-10 px-3 text-start font-medium last:pe-0">Attention</th>
          {managing && <th scope="col" className="h-10 w-10"><span className="sr-only">Actions</span></th>}
        </tr>
      </thead>
      <tbody className="@max-xl:block">
        {found.slice(0, shownRows).map((row) => <tr key={row.key} className="border-b border-border last:border-0 @max-xl:flex @max-xl:flex-col @max-xl:gap-1 @max-xl:py-2 @max-xl:relative" data-testid="website-row" data-domain={row.domain}>
          <th scope="row" className="py-2 pe-3 text-start font-medium @max-xl:p-0 @max-xl:pe-12"><WebsiteLink row={row} /></th>
          <td className="px-3 py-2 text-muted-foreground @max-xl:p-0"><bdi translate="no" className="wrap-anywhere">{row.server}</bdi></td>
          <td className="px-3 py-2 last:pe-0 @max-xl:p-0">
            <span className="flex flex-wrap gap-1">
              {row.state === "suspended" && <Badge variant="secondary">Suspended</Badge>}
              {row.attention.map((reason) => <Badge key={reason} variant="warning">{reasonLabel(reason)}</Badge>)}
              {row.attention.length === 0 && row.state !== "suspended" && <span className="text-muted-foreground @max-xl:sr-only">Nothing</span>}
            </span>
          </td>
          {managing && <td className="py-1 text-end @max-xl:absolute @max-xl:end-0 @max-xl:top-1 @max-xl:p-0 @max-xl:empty:hidden">{row.manage && <RowMenu label={`Actions for ${row.domain} on ${row.server}`} testId="website-actions">
            <RowItem onClick={() => onState(row.manage!)} danger={row.state !== "suspended"} testId="website-state">{row.state === "suspended" ? "Resume website" : "Suspend website"}</RowItem>
          </RowMenu>}</td>}
        </tr>)}
      </tbody>
    </table></div>}
  </section>;
}

function WebsiteLink({ row }: { row: Row }) {
  const domain = <bdi translate="no" className="wrap-anywhere">{row.domain}</bdi>;
  const look = "text-primary underline-offset-4 hover:underline";
  if (row.local) return <Link to="/websites/sites/$accountId" params={{ accountId: row.href.split("/").pop()! }} className={look}>{domain}</Link>;
  return <a href={row.href} target="_blank" rel="noopener noreferrer" className={look}>{domain}<span className="sr-only"> (on {hostOf(row.href)}, in a new tab)</span></a>;
}

const labels: Record<FieldName, string> = { name: "Name (optional)", address: "Address of its panel", token: "Look only token" };

function ServerForm({ server, revision, onDone, onCancel }: { server?: Other; revision: number; onDone: (message: Said) => void; onCancel: () => void }) {
  const { viewer } = useShell();
  const ids = useId();
  const change = useChange<"save">();
  const [values, setValues] = useState<Values>({ name: server?.name ?? "", address: server?.address ?? "", token: "" });
  const [wrong, setWrong] = useState<Partial<Record<string, string>>>({});
  const busy = Boolean(change.busy);
  const csrf = viewer.session?.csrf_token ?? "";
  const set = (next: Partial<Values>) => { setValues({ ...values, ...next }); setWrong({}); };
  const save = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const found = problems(values, server);
    setWrong(found);
    const first = Object.keys(found)[0];
    if (first) { document.getElementById(`${ids}-${first}`)?.focus(); return; }
    void change.run("save", server ? whatFailed.change : whatFailed.add,
      () => (server ? changeServer(server.id, values, revision, csrf) : addServer(values, revision, csrf)),
      () => { onDone({ done: server ? "The changes were saved." : "The server was added." }); return ""; });
  };
  const failed = change.failed("save");
  const field = (name: FieldName, hint: string, input: { type: string; dir?: "ltr"; placeholder?: string }) =>
    <Field data-invalid={wrong[name] ? true : undefined}>
      <FieldLabel htmlFor={`${ids}-${name}`}>{labels[name]}</FieldLabel>
      <Input id={`${ids}-${name}`} {...input} autoComplete="off" spellCheck={false} value={values[name]} disabled={busy} aria-invalid={wrong[name] ? true : undefined}
        aria-describedby={`${ids}-${name}-hint${wrong[name] ? ` ${ids}-${name}-error` : ""}`} onChange={(event) => set({ [name]: event.target.value })} data-testid={`server-${name}`} />
      <FieldDescription id={`${ids}-${name}-hint`} className="text-start">{hint}</FieldDescription>
      {wrong[name] && <FieldError id={`${ids}-${name}-error`} data-testid={`server-${name}-error`}><span className="sr-only">Error: </span>{wrong[name]}</FieldError>}
    </Field>;
  return <form method="post" onSubmit={save} noValidate className="grid gap-4" data-testid="server-form">
    <DialogHeader>
      <DialogTitle className="leading-snug">{server ? "Change this server" : "Add a server"}</DialogTitle>
      <DialogDescription className="text-start">With this token the panel only reads from it. On that server, create a token under Security, API tokens, with Look only access.</DialogDescription>
    </DialogHeader>
    <FieldGroup className="gap-4">
      {field("address", "Such as https://panel.example.com. It needs a certificate from a public authority.", { type: "url", dir: "ltr" })}
      {field("token", server ? "Leave empty to keep the saved token. A new address needs it again." : "It is saved on this server and never shown again.", { type: "password", dir: "ltr" })}
      {field("name", "What you call it. Empty shows the server's own name.", { type: "text" })}
    </FieldGroup>
    {failed && <ProblemAlert problem={failed} testId="server-save-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      <Button type="submit" disabled={busy} focusableWhenDisabled data-testid="server-save">{busy ? spinner : <Server aria-hidden="true" />}{busy ? "Saving…" : server ? "Save" : "Add server"}</Button>
    </DialogFooter>
  </form>;
}

function RemoveForm({ server, revision, onDone, onCancel }: { server: Other; revision: number; onDone: (message: Said) => void; onCancel: () => void }) {
  const { viewer } = useShell();
  const change = useChange<"remove">();
  const busy = Boolean(change.busy);
  const name = serverName(server);
  const failed = change.failed("remove");
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    void change.run("remove", whatFailed.remove, () => removeServer(server.id, revision, viewer.session?.csrf_token ?? ""),
      () => { onDone({ done: `${name} was removed from this list.`, more: `Nothing changed on that server. Revoke ${server.manage ? "both tokens" : "the token"} there, under Security, API tokens.` }); return ""; });
  };
  return <form method="post" onSubmit={submit} className="grid gap-4" data-testid="server-remove-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Remove <bdi translate="no">{name}</bdi>?</DialogTitle>
      <DialogDescription className="text-start">{server.manage ? "This panel forgets its address and both tokens. Nothing changes on that server: the tokens still exist there until you revoke them under Security, API tokens." : "This panel forgets its address and token. Nothing changes on that server: the token still exists there until you revoke it under Security, API tokens."}</DialogDescription>
    </DialogHeader>
    {failed && <ProblemAlert problem={failed} testId="server-remove-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Keep it</Button>
      <Button type="submit" variant="destructive" disabled={busy} focusableWhenDisabled data-testid="server-remove-confirm">{busy ? spinner : null}Remove</Button>
    </DialogFooter>
  </form>;
}
