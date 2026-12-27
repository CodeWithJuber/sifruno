import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Container, FileText, Info, Play, Plus, RefreshCw, Settings2, Square, TriangleAlert, Undo2, X } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { useSectionLanding } from "@/hooks/use-section-landing";
import { formatDateTime, formatNumber } from "@/lib/format";
import { pollWhileUsed } from "@/lib/resource-use";
import {
  changeContainer, ContainerApiError, containerStatus, doneText, draftOf, getContainer, getContainerLog, maxVariables, offers, readDraft, setContainer, unfinishedText, whatFailed, workingText,
} from "@/lib/website-container";
import type { ContainerAction, ContainerDraft, ContainerLine, ContainerProblems, EnvDraft, WebsiteContainer } from "@/lib/website-container";
import type { WebsiteDetail } from "@/lib/websites-api";
import { onlyYourHostCan } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { Outcome } from "../WebsitesPage";
import { BusyButton } from "./busy-button";
import type { Announcer } from "./state";
import { useChange, useHostName, useRead } from "./state";

// The Settings tab's "App in a container": a PHP website's domain shows a
// program from a container image, such as one in Node, Python or Go. An
// admin sets it up here, stops, starts, changes and removes it. A customer
// sees it only when there is one: whether it runs, and its last lines.
// What is sent and said is in lib/website-container.ts.

export const containerAnchor = "container";
const sectionClass = "rounded-lg border border-border bg-card flex scroll-mt-20 flex-col gap-4 p-4 md:p-6";
type Change = "set" | ContainerAction;
// How often the page reads again: soon while the app is about to be
// something else, and now and then to see one that ended.
const soonMs = 4_000, quietMs = 30_000;

export function ContainerSection({ site, announcer }: { site: WebsiteDetail; announcer: Announcer }) {
  const ids = useId();
  const { viewer } = useShell();
  const hostName = useHostName();
  const read = useRead<WebsiteContainer>(undefined, (signal) => getContainer(site.account_id, { signal }), whatFailed.read);
  const app = read.data;
  const log = useRead<ContainerLine[]>(undefined, (signal) => getContainerLog(site.account_id, { signal }), whatFailed.log, Boolean(app?.set_up));
  const change = useChange<Change>(announcer);
  const [form, setForm] = useState(false);
  const [asking, setAsking] = useState(false);
  const [refused, setRefused] = useState<ContainerProblems>();
  const sectionRef = useRef<HTMLElement>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useSectionLanding(containerAnchor, sectionRef, headingRef);

  const retry = read.retry, readLog = log.retry;
  // As it was when it was read: it depends on how long ago the app started.
  const status = useMemo(() => (app?.set_up ? containerStatus(app) : undefined), [app]);
  const unsettled = Boolean(app && (app.working || status?.tone === "info" || app.status.state === "failing"));
  // A form that is open keeps what it was opened with, so the page does not
  // read under it; and a change brings the app back itself.
  const follow = Boolean(app && (app.set_up || app.working)) && !form && !change.busy;
  useEffect(() => {
    if (!follow) return;
    return pollWhileUsed(() => { retry(); readLog(); }, { every: unsettled ? soonMs : quietMs, target: window, visible: () => document.visibilityState === "visible" });
  }, [follow, unsettled, retry, readLog]);
  // Suspending or resuming the website stops and starts its app.
  const seen = useRef(site.state);
  useEffect(() => { if (seen.current !== site.state) { seen.current = site.state; retry(); readLog(); } }, [site.state, retry, readLog]);

  const run = async (name: Change, work: () => Promise<WebsiteContainer>): Promise<boolean> => {
    if (!app) return false;
    setRefused(undefined);
    let fields: ContainerProblems | undefined;
    const ok = await change.run(name, whatFailed[name], async () => {
      try { return await work(); } catch (error) {
        if (error instanceof ContainerApiError) {
          fields = error.fields;
          // The app changed, or no one can say how the change ended: show
          // what the server has now.
          if (error.status === 409 || error.status === 0 || error.status >= 500) retry();
        }
        throw error;
      }
    }, (next) => { read.replace(next); readLog(); return doneText(name, app, next, site.domain); });
    if (!ok) { setRefused(fields); readLog(); }
    return ok;
  };
  const act = (action: ContainerAction) => run(action, () => changeContainer(site.account_id, action, app?.revision ?? 0));
  const start = async (draft: ContainerDraft) => {
    const { input, rows } = readDraft(draft);
    if (await run("set", () => setContainer(site.account_id, input, app?.revision ?? 0, rows))) { setForm(false); headingRef.current?.focus(); }
  };
  const goBack = async () => {
    const ok = await act("remove");
    setAsking(false);
    if (ok) headingRef.current?.focus();
  };
  const openForm = () => { change.reset(); setRefused(undefined); setForm(true); };
  const closeForm = () => { change.reset(); setRefused(undefined); setForm(false); retry(); headingRef.current?.focus(); };

  // A website without one says nothing of it to a customer, not even while
  // the page asks.
  if (viewer.restricted && !app?.set_up) return null;

  const may = app ? offers(app, site.state) : undefined;
  const busy = change.busy;
  const working = busy ? workingText(busy, app?.image ?? "") : app?.working ? workingText(app.working, app.working_image) : "";
  const failed = (["start", "stop", "newest", "remove"] as const).map((name) => change.failed(name)).find(Boolean);

  return <section ref={sectionRef} id={containerAnchor} className={sectionClass} aria-labelledby={`${ids}-heading`} data-testid="site-container"
    data-state={app ? (app.set_up ? app.status.state : "none") : ""} data-revision={app?.revision ?? ""} data-busy={busy ?? app?.working ?? ""}>
    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
      <div className="flex min-w-0 grow basis-64 flex-col gap-1">
        <h2 id={`${ids}-heading`} ref={headingRef} tabIndex={-1} className="scroll-mt-24 text-base outline-none">App in a container</h2>
        {status && !working && <span data-testid="container-status" data-tone={status.tone}><StatusLight tone={status.tone} label={status.label} lead="since" {...(app?.status.since ? { at: app.status.since } : {})} /></span>}
        {status?.hint && !working && <div className="text-sm text-foreground" data-testid="container-hint">{status.hint}</div>}
      </div>
      {app?.set_up && !form && <div className="flex flex-wrap gap-2">
        {(may?.stop || busy === "stop") && <BusyButton variant="outline" busy={busy === "stop"} busyLabel="Stopping…" disabled={Boolean(busy)} onClick={() => void act("stop")} data-testid="container-stop"><Square data-icon="inline-start" aria-hidden="true" />Stop</BusyButton>}
        {(may?.start || busy === "start") && <BusyButton busy={busy === "start"} busyLabel="Starting…" disabled={Boolean(busy)} onClick={() => void act("start")} data-testid="container-start"><Play data-icon="inline-start" aria-hidden="true" />Start</BusyButton>}
        {may?.set && <Button variant="outline" disabled={Boolean(busy)} onClick={openForm} data-testid="container-change"><Settings2 data-icon="inline-start" aria-hidden="true" />Change</Button>}
      </div>}
    </div>

    {read.problem && <ProblemAlert problem={read.problem} onRetry={read.retry} testId="container-problem" />}
    {!app && read.loading && <div aria-busy="true"><span className="sr-only">Loading this website's app</span><Skeleton className="h-12 w-full" /></div>}
    <div role="status" className="flex items-start gap-2 text-sm text-foreground empty:hidden" data-testid="container-working">{working && <><progress className="wizard-spinner mt-0.5" aria-hidden="true" /><span className="min-w-0 wrap-anywhere">{working}</span></>}</div>

    {app?.editable && app.unfinished && !working && <Alert variant="warning" data-testid="container-unfinished"><TriangleAlert aria-hidden="true" /><AlertDescription>{unfinishedText(app)}</AlertDescription></Alert>}

    {app && !app.set_up && !form && !working && (app.offered
      ? <Empty className="border border-dashed border-border py-6" data-testid="container-empty">
        <EmptyHeader>
          <EmptyMedia variant="icon"><Container aria-hidden="true" /></EmptyMedia>
          <EmptyTitle>This website shows public_html</EmptyTitle>
          <EmptyDescription>It can show a program from a container image instead, such as an app in Node, Python or Go, on the same domain and certificate.</EmptyDescription>
        </EmptyHeader>
        {may?.set
          ? <EmptyContent><Button variant="outline" onClick={openForm} data-testid="container-open"><Container data-icon="inline-start" aria-hidden="true" />Set up an app</Button></EmptyContent>
          : <EmptyContent className="text-sm text-muted-foreground">{site.state === "suspended" ? "This website is suspended. Resume it first." : "The hosting account is not active, so nothing can be set up now."}</EmptyContent>}
      </Empty>
      : <div className="text-sm text-muted-foreground" data-testid="container-off">
        This website could show a program from a container image, such as an app in Node, Python or Go. This server does not take such apps yet: run the installer again on the server with the options you installed with and <code translate="no" className="font-mono text-xs whitespace-nowrap">--containers</code>, then reload this page.
      </div>)}

    {app && form && <ContainerForm app={app} busy={busy === "set"} refused={refused} onSubmit={start} onCancel={closeForm}
      problem={change.failed("set") && <ProblemAlert problem={change.failed("set")!} testId="container-form-problem" />} />}

    <Outcome text={form || busy ? "" : change.notice} testId="container-outcome" />
    {failed && <ProblemAlert problem={failed} testId="container-change-problem"><Button variant="outline" size="sm" onClick={() => { change.reset(); headingRef.current?.focus(); }}>Dismiss</Button></ProblemAlert>}

    {app?.set_up && !form && <>
      <dl className="grid gap-3 text-sm sm:grid-cols-2">
        <Fact label="Image" value={app.image} testId="container-image" />
        <Fact label="The app's port" value={String(app.port)} testId="container-port" />
        {app.editable && app.command && <Fact label="Command" value={app.command} testId="container-command" />}
        {app.editable && app.env_names.length > 0 && <Fact label="Variables" value={app.env_names.join(", ")} testId="container-env" />}
      </dl>
      <LogLines lines={log.data} problem={log.problem && <ProblemAlert problem={log.problem} onRetry={log.retry} testId="container-log-problem" />} />
      {app.editable
        ? <div className="text-sm text-muted-foreground">Visitors do not see <code translate="no" className="font-mono text-xs">public_html</code> while the app is here, and its files stay. What the app writes to <code translate="no" className="font-mono text-xs">/data</code> is the folder <code translate="no" className="font-mono text-xs">app-data</code> in the website's files, and is in its backups.</div>
        : <div className="text-sm text-foreground wrap-anywhere" data-testid="container-host">{onlyYourHostCan("stop, start or change the app", hostName)}</div>}
      {app.editable && !app.offered && <Alert variant="info" data-testid="container-off"><Info aria-hidden="true" /><AlertDescription>This server takes no new apps in containers now, so this one can be stopped, started and removed, but not changed. To change it, run the installer again on the server with the options you installed with and --containers.</AlertDescription></Alert>}
      {app.editable && site.state === "suspended" && <div className="text-sm text-muted-foreground">Resume the website to start the app again or change it.</div>}
      {(may?.newest || may?.remove) && <div className="flex flex-wrap gap-2">
        {may.newest && <BusyButton variant="outline" size="sm" busy={busy === "newest"} busyLabel="Getting the newest…" disabled={Boolean(busy)} onClick={() => void act("newest")} data-testid="container-newest"><RefreshCw data-icon="inline-start" aria-hidden="true" />Get the newest</BusyButton>}
        {may.remove && <Button variant="ghost" size="sm" disabled={Boolean(busy)} onClick={() => { change.reset(); setAsking(true); }} data-testid="container-remove"><Undo2 data-icon="inline-start" aria-hidden="true" />Back to PHP</Button>}
      </div>}
      {app.editable && <details className="text-sm">
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
        <div className="mt-2 flex flex-col gap-1 text-muted-foreground">
          <div>Image ID: <code dir="ltr" translate="no" className="font-mono text-xs wrap-anywhere text-foreground" data-testid="container-image-id">{app.image_id}</code></div>
          <div>A restart runs this same image. "Get the newest" asks for a newer one under the same name.</div>
          <div>Times it ended by itself since it was started: {formatNumber(app.status.restarts)}. All it wrote is in the server's journal, for as long as that keeps it.</div>
        </div>
      </details>}
    </>}

    <Dialog open={asking} onOpenChange={(next) => { if (!busy) setAsking(next); }}>
      <DialogContent className="sm:max-w-md" finalFocus={() => headingRef.current ?? true} data-testid="container-remove-dialog">
        <DialogHeader>
          <DialogTitle>Back to PHP?</DialogTitle>
          <DialogDescription>{site.domain} shows the files in public_html again. The app stops, and its image, its settings and its variables are deleted. The folder app-data stays with the website's files.</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={Boolean(busy)}>Cancel</DialogClose>
          <BusyButton variant="destructive" busy={busy === "remove"} busyLabel="Going back…" onClick={() => void goBack()} data-testid="container-remove-confirm">Back to PHP</BusyButton>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </section>;
}

function Fact({ label, value, testId }: { label: string; value: string; testId: string }) {
  return <div className="flex min-w-0 flex-col gap-1 rounded-lg border border-border p-3">
    <dt className="text-xs text-muted-foreground">{label}</dt>
    <dd><code className="font-mono text-sm wrap-anywhere text-foreground" translate="no" dir="ltr" data-testid={testId}>{value}</code></dd>
  </div>;
}

// What the app wrote last, the newest at the end and in view.
function LogLines({ lines, problem }: { lines?: ContainerLine[]; problem?: React.ReactNode }) {
  const ids = useId();
  const box = useRef<HTMLDivElement>(null);
  const atEnd = useRef(true);
  useEffect(() => { const el = box.current; if (el && atEnd.current) el.scrollTop = el.scrollHeight; }, [lines]);
  return <div className="flex min-w-0 flex-col gap-2">
    <h3 id={`${ids}-log`} className="text-sm font-medium">The app's last lines</h3>
    {problem}
    {lines && (lines.length === 0
      ? <div className="flex items-center gap-2 text-sm text-muted-foreground" data-testid="container-log-empty"><FileText className="size-4 shrink-0" aria-hidden="true" />It has written nothing yet.</div>
      : <div ref={box} role="region" aria-labelledby={`${ids}-log`} tabIndex={0} dir="ltr" translate="no" data-testid="container-log"
        onScroll={(event) => { const el = event.currentTarget; atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24; }}
        className="max-h-72 overflow-auto rounded-lg border border-border bg-muted/40 p-3 font-mono text-xs text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none">
        {lines.map((line, i) => <div key={`${line.at}-${i}`} className="grid gap-x-3 sm:grid-cols-[max-content_minmax(0,1fr)]">
          <time dateTime={line.at} className="text-muted-foreground tabular-nums">{formatDateTime(line.at, "auto")}</time>
          <span className="wrap-anywhere whitespace-pre-wrap">{line.text}</span>
        </div>)}
      </div>)}
  </div>;
}

// The image, the port, the command and the variables. It stays open, with
// what was typed, until the app runs.
function ContainerForm({ app, busy, refused, problem, onSubmit, onCancel }: { app: WebsiteContainer; busy: boolean; refused?: ContainerProblems; problem?: React.ReactNode; onSubmit: (draft: ContainerDraft) => void; onCancel: () => void }) {
  const ids = useId();
  const [draft, setDraft] = useState<ContainerDraft>(() => draftOf(app));
  // Problems show from the first press of the button on.
  const [pressed, setPressed] = useState(false);
  // What the server refused shows until the form is changed.
  const [edited, setEdited] = useState(false);
  const formRef = useRef<HTMLFormElement>(null);
  const nextKey = useRef(app.env_names.length);
  const added = useRef<number | undefined>(undefined);
  useEffect(() => { formRef.current?.querySelector<HTMLInputElement>("input")?.focus(); }, []);
  useEffect(() => { setEdited(false); }, [refused]);
  const { problems, ok } = readDraft(draft);
  const own: ContainerProblems = pressed ? problems : { env: {} };
  const theirs: ContainerProblems = !edited && refused ? refused : { env: {} };
  const said = { image: own.image ?? theirs.image, port: own.port ?? theirs.port, command: own.command ?? theirs.command, env: { ...theirs.env, ...own.env } };
  const firstWrong = [said.image, said.port, said.command, ...Object.values(said.env)].some(Boolean);
  // Focus the first field with a message, once it is on the page.
  const look = useRef(false);
  useEffect(() => { if (refused) look.current = true; }, [refused]);
  useEffect(() => {
    if (look.current && firstWrong && !busy) { look.current = false; formRef.current?.querySelector<HTMLInputElement>("[aria-invalid=true]")?.focus(); }
    if (added.current !== undefined) { formRef.current?.querySelector<HTMLInputElement>(`[data-env-name="${added.current}"]`)?.focus(); added.current = undefined; }
  });
  const edit = (next: Partial<ContainerDraft>) => { setDraft((d) => ({ ...d, ...next })); setEdited(true); };
  const editRow = (key: number, next: Partial<EnvDraft>) => { setDraft((d) => ({ ...d, env: d.env.map((row) => row.key === key ? { ...row, ...next } : row) })); setEdited(true); };
  const add = () => { const key = nextKey.current++; added.current = key; edit({ env: [...draft.env, { key, name: "", value: "", saved: false }] }); };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setPressed(true);
    if (!ok) { look.current = true; return; }
    onSubmit(draft);
  };
  const plain = { autoComplete: "off", autoCorrect: "off", autoCapitalize: "none", spellCheck: false, dir: "ltr" as const, translate: "no" as const, disabled: busy };
  const field = (name: "image" | "port" | "command", label: string, hint: string, extra: React.ComponentProps<typeof Input> = {}) => {
    const error = said[name];
    return <Field data-invalid={error ? true : undefined}>
      <FieldLabel htmlFor={`${ids}-${name}`}>{label}</FieldLabel>
      <Input id={`${ids}-${name}`} name={`container-${name}`} {...plain} {...extra} value={draft[name]} onChange={(event) => edit({ [name]: event.currentTarget.value })}
        aria-invalid={error ? true : undefined} aria-describedby={`${ids}-${name}-hint${error ? ` ${ids}-${name}-error` : ""}`} data-testid={`container-input-${name}`} />
      <FieldDescription id={`${ids}-${name}-hint`}>{hint}</FieldDescription>
      {error && <FieldError id={`${ids}-${name}-error`} data-testid={`container-error-${name}`}><span className="sr-only">Error: </span>{error}</FieldError>}
    </Field>;
  };
  return <form ref={formRef} onSubmit={submit} noValidate className="flex flex-col gap-5" data-testid="container-form">
    {field("image", "Image", "From docker.io, ghcr.io or quay.io, with its version after the colon. An image that needs a password cannot be used.", { placeholder: "docker.io/library/node:24-alpine", required: true })}
    {field("port", "The app's port", "The port the app listens on inside the container; its documentation names it. The app also gets it as the variable PORT. No port of the server is opened.", { inputMode: "numeric", placeholder: "3000", required: true, className: "max-w-32" })}
    {field("command", "Command (optional)", "Leave it empty to run what the image runs by itself. Do not put a password here: other websites on this server can read a command. Use a variable.", { placeholder: "node /data/server.js" })}
    <fieldset className="flex min-w-0 flex-col gap-3" data-testid="container-variables">
      <legend className="mb-1 text-sm font-medium">Variables (optional)</legend>
      <div className="text-sm text-muted-foreground">What the app reads from its environment, such as a key or an address. The values are not shown again after you save them. The website's own programs, such as its cron jobs, can read them: they run as the same Linux user.</div>
      {draft.env.map((row) => {
        const error = said.env[row.key];
        const label = row.name.trim() || "the new variable";
        return <Field key={row.key} data-invalid={error ? true : undefined} data-testid="container-variable">
          <div className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2 sm:grid-cols-[minmax(0,2fr)_minmax(0,3fr)_auto]">
            <div className="flex min-w-0 flex-col gap-2 max-sm:col-span-2">
              <FieldLabel htmlFor={`${ids}-name-${row.key}`} className="text-xs text-muted-foreground">Name</FieldLabel>
              <Input id={`${ids}-name-${row.key}`} {...plain} readOnly={row.saved} value={row.name} data-env-name={row.key} aria-invalid={error ? true : undefined} aria-describedby={error ? `${ids}-env-${row.key}-error` : undefined}
                onChange={(event) => editRow(row.key, { name: event.currentTarget.value })} data-testid="container-variable-name" />
            </div>
            <div className="flex min-w-0 flex-col gap-2">
              <FieldLabel htmlFor={`${ids}-value-${row.key}`} className="text-xs text-muted-foreground">{row.saved ? "New value" : "Value"}</FieldLabel>
              <Input id={`${ids}-value-${row.key}`} {...plain} value={row.value} placeholder={row.saved ? "Saved. Type to replace it" : undefined} aria-invalid={error ? true : undefined} aria-describedby={error ? `${ids}-env-${row.key}-error` : undefined}
                onChange={(event) => editRow(row.key, { value: event.currentTarget.value })} data-testid="container-variable-value" />
            </div>
            <Button type="button" variant="ghost" size="icon" disabled={busy} aria-label={`Remove ${label}`} onClick={() => edit({ env: draft.env.filter((other) => other.key !== row.key) })} data-testid="container-variable-remove"><X aria-hidden="true" /></Button>
          </div>
          {error && <FieldError id={`${ids}-env-${row.key}-error`} data-testid="container-error-env"><span className="sr-only">Error: </span>{error}</FieldError>}
        </Field>;
      })}
      {draft.env.length < maxVariables && <Button type="button" variant="outline" size="sm" className="w-fit" disabled={busy} onClick={add} data-testid="container-variable-add"><Plus data-icon="inline-start" aria-hidden="true" />Add a variable</Button>}
    </fieldset>
    <Alert variant="info">
      <Info aria-hidden="true" />
      <AlertDescription>The app runs as this website's own user, within its limits. It writes only to <code translate="no" className="font-mono text-xs">/data</code>, which it keeps, and <code translate="no" className="font-mono text-xs">/tmp</code>. An image that starts as root and then changes to other users, as those of nginx, Apache and most databases do, does not run here. The app reaches the internet, but not the databases of this server.</AlertDescription>
    </Alert>
    {problem}
    <div className="flex flex-wrap gap-2">
      <BusyButton type="submit" busy={busy} busyLabel="Starting…" data-testid="container-submit">{app.set_up ? "Save and start" : "Start"}</BusyButton>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel} data-testid="container-cancel">Cancel</Button>
    </div>
  </form>;
}
