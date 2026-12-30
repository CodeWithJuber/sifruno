import { useEffect, useId, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { CircleCheck, ExternalLink, LoaderCircle, Plus, Search, Server } from "lucide-react";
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
import { RowItem, RowMenu } from "@/components/row-menu";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { formatBytes, formatNumber } from "@/lib/format";
import { addServer, changeServer, hostOf, missingFrom, needingAttention, percent, problems, readRoute, readServers, reasonLabel, removeServer, searchRows, serverName, thisName, websiteRows, whatFailed } from "@/lib/servers-api";
import type { Field as FieldName, Other, Reading, Readings, Row, Space, Values } from "@/lib/servers-api";
import { useShell } from "@/shell/context";
import { useChange, useRead } from "@/websites/state";

// Servers: one list of this server and the other Sifruno servers an admin
// added, and one list of all their websites. It only looks: "Open" and each website lead to
// that server's own panel, where the person signs in as usual. The other
// servers' words are shown as text, never as markup.

// One server's row in the list; its readings line up from row to row.
const row = "flex min-w-0 flex-col gap-3 py-4";
const spinner = <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />;
// The most websites listed at once; the search finds the rest.
const shownRows = 100;

// What a finished change says, and what is left to do after it.
type Said = { done: string; more?: string };
type DialogState = { view: "add" } | { view: "change"; server: Other } | { view: "remove"; server: Other };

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

  if (!allowed) return null;
  const done = (message: Said) => { setDialog(undefined); setSaid(message); read.retry(); };
  return <div className="flex w-full flex-col gap-6" data-testid="servers">
    <PageActions><Button onClick={() => { setSaid(undefined); setDialog({ view: "add" }); }} disabled={!data} data-testid="add-server"><Plus aria-hidden="true" data-icon="inline-start" />Add a server</Button></PageActions>
    <div role="status" className="empty:sr-only" data-testid="servers-notice">{said && <Alert variant="success" role={undefined}>
      <CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{said.done}</AlertTitle>{said.more && <AlertDescription className="wrap-anywhere">{said.more}</AlertDescription>}
    </Alert>}</div>
    {read.problem && <ProblemAlert problem={read.problem} onRetry={read.retry} retrying={read.loading} testId="servers-problem" />}
    {!data && !read.problem && <div role="status" aria-label="Asking the servers…" className="flex flex-col gap-3"><Skeleton className="h-28" /><Skeleton className="h-28" /></div>}
    {data && <>
      <ul role="list" className="@container min-w-0 divide-y divide-border rounded-lg border border-border bg-card px-4 md:px-6" aria-label="Servers">
        <li className="min-w-0"><ThisServer reading={data.this} /></li>
        {data.others.map((o) => <li key={o.id} className="min-w-0"><OtherServer server={o} onChange={() => { setSaid(undefined); setDialog({ view: "change", server: o }); }} onRemove={() => { setSaid(undefined); setDialog({ view: "remove", server: o }); }} /></li>)}
      </ul>
      {data.others.length === 0 && <AddHint />}
      <Websites readings={data} />
    </>}
    <Dialog open={dialog !== undefined} onOpenChange={(open) => { if (!open) setDialog(undefined); }}>
      {dialog && data && <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg">
        {dialog.view === "remove"
          ? <RemoveForm server={dialog.server} revision={data.revision} onDone={done} onCancel={() => setDialog(undefined)} />
          : <ServerForm key={dialog.view === "change" ? dialog.server.id : "new"} server={dialog.view === "change" ? dialog.server : undefined} revision={data.revision} onDone={done} onCancel={() => setDialog(undefined)} />}
      </DialogContent>}
    </Dialog>
  </div>;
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
  </dl>;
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

function OtherServer({ server, onChange, onRemove }: { server: Other; onChange: () => void; onRemove: () => void }) {
  const name = serverName(server);
  const reading = server.reading;
  return <article className={row} data-testid="server-card" data-address={server.address}>
    <div className="flex min-w-0 flex-wrap items-start justify-between gap-x-4 gap-y-2">
      <div className="flex min-w-0 flex-col gap-1">
        <h2 className="min-w-0 text-base"><bdi translate="no" className="wrap-anywhere">{name}</bdi></h2>
        <bdi dir="ltr" translate="no" className="text-sm wrap-anywhere text-muted-foreground">{server.address}</bdi>
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <StatusLight tone={reading ? "success" : "danger"} label={reading ? "Answering" : "Not shown"} at={server.asked_at} lead="asked" />
        <Button variant="outline" size="sm" nativeButton={false} render={<a href={`${server.address}/`} target="_blank" rel="noopener noreferrer" />} data-testid="server-open">
          Open<ExternalLink className="rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> the panel of {name}, in a new tab</span>
        </Button>
        <RowMenu label={`More for ${name}`} testId="server-actions">
          <RowItem onClick={onChange} testId="server-change">Change name, address or token</RowItem>
          <RowItem onClick={onRemove} danger testId="server-remove">Remove from this list</RowItem>
        </RowMenu>
      </div>
    </div>
    {reading && <Numbers reading={reading} />}
    {server.problem && <ProblemAlert problem={{ ...server.problem, status: 0 }} testId="server-problem" />}
  </article>;
}

function Websites({ readings }: { readings: Readings }) {
  const id = useId();
  const [typed, setTyped] = useState("");
  const all = websiteRows(readings);
  const found = searchRows(all, typed);
  const missing = missingFrom(readings);
  return <section aria-labelledby={`${id}-heading`} className="@container flex min-w-0 flex-col gap-3" data-testid="all-websites">
    <h2 id={`${id}-heading`}>All websites</h2>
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
          <th scope="col" className="h-10 ps-3 text-start font-medium">Attention</th>
        </tr>
      </thead>
      <tbody className="@max-xl:block">
        {found.slice(0, shownRows).map((row) => <tr key={row.key} className="border-b border-border last:border-0 @max-xl:flex @max-xl:flex-col @max-xl:gap-1 @max-xl:py-2" data-testid="website-row" data-domain={row.domain}>
          <th scope="row" className="py-2 pe-3 text-start font-medium @max-xl:p-0"><WebsiteLink row={row} /></th>
          <td className="px-3 py-2 text-muted-foreground @max-xl:p-0"><bdi translate="no" className="wrap-anywhere">{row.server}</bdi></td>
          <td className="py-2 ps-3 @max-xl:p-0">
            <span className="flex flex-wrap gap-1">
              {row.state === "suspended" && <Badge variant="secondary">Suspended</Badge>}
              {row.attention.map((reason) => <Badge key={reason} variant="warning">{reasonLabel(reason)}</Badge>)}
              {row.attention.length === 0 && row.state !== "suspended" && <span className="text-muted-foreground @max-xl:sr-only">Nothing</span>}
            </span>
          </td>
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
      <DialogDescription className="text-start">This panel will only read from it. On that server, create a token under Security, API tokens, with Look only access.</DialogDescription>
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
      () => { onDone({ done: `${name} was removed from this list.`, more: "Nothing changed on that server. Revoke the token there, under Security, API tokens." }); return ""; });
  };
  return <form method="post" onSubmit={submit} className="grid gap-4" data-testid="server-remove-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Remove <bdi translate="no">{name}</bdi>?</DialogTitle>
      <DialogDescription className="text-start">This panel forgets its address and token. Nothing changes on that server: the token still exists there until you revoke it under Security, API tokens.</DialogDescription>
    </DialogHeader>
    {failed && <ProblemAlert problem={failed} testId="server-remove-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Keep it</Button>
      <Button type="submit" variant="destructive" disabled={busy} focusableWhenDisabled data-testid="server-remove-confirm">{busy ? spinner : null}Remove</Button>
    </DialogFooter>
  </form>;
}
