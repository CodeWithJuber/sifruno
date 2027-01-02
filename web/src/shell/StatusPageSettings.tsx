import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { ExternalLink, RefreshCw } from "lucide-react";
import { CopyButton } from "@/BackupParts";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { formatDateTime } from "@/lib/format";
import { noteCount } from "@/lib/website-note";
import { calledOff, closeMessage, draftProblems, fieldTime, firstTimes, getStatusSettings, isFinished, localField, messageTitle, newestFirst, pageAddress, pagePath, readRoute, removeMessage, StatusPageError, summaryOf, switchStatusPage, textProblem, timeProblems, updateMessage, whatFailed, writeMessage } from "@/lib/status-page";
import type { Draft, DraftField, Message, MessageKind, StatusSettings } from "@/lib/status-page";
import { useShell } from "@/shell/context";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { BusyButton } from "@/websites/busy-button";
import { useChange, useRead } from "@/websites/state";

// Settings, Status page: whether anyone may open /status, and the messages on
// it. Admins only: the routes are adminOnly, so a customer and an admin
// viewing as one never get the section. The words, the rules and the
// requests are lib/status-page.ts; the page itself is StatusPage.tsx.

const when = (at?: string) => at ? formatDateTime(at, "auto") : "";

// What a message is at now, in the words of the page.
function messageState(m: Message): string {
  const times = m.kind === "maintenance" ? `From ${when(m.starts)} to ${when(m.ends)}` : "";
  switch (m.state) {
    case "planned": return `${times}. Not begun yet.`;
    case "now": return `${times}. Under way.`;
    case "over": return `${times}. Its time is over; it goes away after 7 days.`;
    case "closed": return `${times ? `${times}. ` : ""}${calledOff(m) ? "Called off" : "Closed"} ${when(m.closed_at)}; it goes away after 7 days.`;
    default: return "Open, at the top of the page.";
  }
}

type Change = ReturnType<typeof useChange<string>>;
// Sends one change; the answer is the whole page, which takes the place of
// what was shown.
type Send = (name: string, what: string, said: string, work: (revision: number, csrf: string) => Promise<StatusSettings>) => Promise<boolean>;
type Problems = Partial<Record<DraftField, string>>;

function TextField({ id, label, hint, value, problem, busy, onChange, testId }: { id: string; label: string; hint?: string; value: string; problem?: string; busy: boolean; onChange: (value: string) => void; testId: string }) {
  return <Field data-invalid={problem ? true : undefined}>
    <FieldLabel htmlFor={id}>{label}</FieldLabel>
    <Textarea id={id} dir="auto" rows={4} className="max-h-[40dvh] min-h-24" value={value} readOnly={busy} onChange={(event) => onChange(event.target.value)}
      aria-invalid={problem ? true : undefined} aria-describedby={`${hint ? `${id}-hint ` : ""}${id}-count${problem ? ` ${id}-error` : ""}`} data-testid={testId} />
    {hint && <FieldDescription id={`${id}-hint`}>{hint}</FieldDescription>}
    <div id={`${id}-count`} className="text-xs text-muted-foreground tabular-nums">{noteCount(value)}</div>
    {problem && <FieldError id={`${id}-error`} data-testid={`${testId}-error`}><span className="sr-only">Error: </span>{problem}</FieldError>}
  </Field>;
}

function TimeField({ id, label, value, problem, busy, onChange, testId }: { id: string; label: string; value: string; problem?: string; busy: boolean; onChange: (value: string) => void; testId: string }) {
  return <Field data-invalid={problem ? true : undefined} className="max-w-xs">
    <FieldLabel htmlFor={id}>{label}</FieldLabel>
    <Input id={id} type="datetime-local" value={value} readOnly={busy} onChange={(event) => onChange(event.target.value)} aria-invalid={problem ? true : undefined} aria-describedby={problem ? `${id}-error` : undefined} data-testid={testId} />
    {problem && <FieldError id={`${id}-error`} data-testid={`${testId}-error`}><span className="sr-only">Error: </span>{problem}</FieldError>}
  </Field>;
}

const clockHint = "On this computer's clock. Each visitor sees the times on their own.";

function WriteForm({ busy, send, onDone }: { busy?: string; send: Send; onDone: () => void }) {
  const ids = useId();
  const [draft, setDraft] = useState<Draft>(() => ({ kind: "problem", text: "", ...firstTimes(new Date()) }));
  const [checked, setChecked] = useState(false);
  const { form } = useRowForm(true);
  const problems: Problems = checked ? draftProblems(draft, Date.now()) : {};
  const set = (part: Partial<Draft>) => setDraft((was) => ({ ...was, ...part }));
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setChecked(true);
    const first = (["text", "starts", "ends"] as const).find((field) => draftProblems(draft, Date.now())[field]);
    if (first) { document.getElementById(`${ids}-${first}`)?.focus(); return; }
    if (await send("write", whatFailed.write, "Saved.", (revision, csrf) => writeMessage(draft, revision, csrf))) onDone();
  };
  return <form ref={form} className="flex min-w-0 flex-col gap-4" onSubmit={(event) => void submit(event)} noValidate data-testid="status-page-write-form">
    <FieldGroup className="gap-4">
      <Field>
        <FieldLabel htmlFor={`${ids}-kind`}>What it is about</FieldLabel>
        <NativeSelect id={`${ids}-kind`} className="w-full max-w-xs" value={draft.kind} disabled={Boolean(busy)} onChange={(event) => set({ kind: event.target.value as MessageKind })} data-testid="status-page-kind">
          <NativeSelectOption value="problem">A problem now</NativeSelectOption>
          <NativeSelectOption value="maintenance">Planned maintenance</NativeSelectOption>
        </NativeSelect>
      </Field>
      <TextField id={`${ids}-text`} label="Message" hint="Anyone can read it. Name no customer and nothing that helps an attacker." value={draft.text} problem={problems.text} busy={Boolean(busy)} onChange={(text) => set({ text })} testId="status-page-text" />
      {draft.kind === "maintenance" && <div className="flex flex-col gap-2">
        <div className="flex flex-wrap gap-4">
          <TimeField id={`${ids}-starts`} label="Starts" value={draft.starts} problem={problems.starts} busy={Boolean(busy)} onChange={(starts) => set({ starts })} testId="status-page-starts" />
          <TimeField id={`${ids}-ends`} label="Ends" value={draft.ends} problem={problems.ends} busy={Boolean(busy)} onChange={(ends) => set({ ends })} testId="status-page-ends" />
        </div>
        <p className="text-sm text-muted-foreground">{clockHint}</p>
      </div>}
    </FieldGroup>
    <div className="flex flex-wrap items-center gap-2">
      <BusyButton type="submit" busy={busy === "write"} busyLabel="Saving…" data-testid="status-page-save">Put it on the page</BusyButton>
      <Button type="button" variant="outline" disabled={Boolean(busy)} onClick={onDone} data-testid="status-page-cancel">Cancel</Button>
    </div>
  </form>;
}

type Doing = "update" | "close" | "remove";

function MessageRow({ message, change, send, onGone, trouble }: { message: Message; change: Change; send: Send; onGone: () => void; trouble: (names: string[]) => React.ReactNode }) {
  const ids = useId();
  const id = message.id ?? "";
  const [doing, setDoing] = useState<Doing>();
  const [words, setWords] = useState("");
  const [ends, setEnds] = useState("");
  const [checked, setChecked] = useState(false);
  const { form, button } = useRowForm(doing !== undefined);
  // The save button that was pressed is disabled while it saves, and the
  // shell then holds the keyboard's place: back to this row once it is done.
  const saved = useRef(false);
  useEffect(() => {
    if (doing || !saved.current) return;
    saved.current = false;
    if (document.activeElement === document.body || document.activeElement?.id === "panel-main") button.current?.focus();
  }, [doing, button]);
  const busy = Boolean(change.busy);
  const closed = message.state === "closed";
  const keptEnd = message.ends ? localField(new Date(message.ends)) : "";
  const newEnd = ends !== keptEnd;
  const problems = (): Problems => {
    const text = doing === "update" ? textProblem(words) : doing === "close" ? textProblem(words, false) : "";
    const end = doing === "update" && message.starts && newEnd ? timeProblems(localField(new Date(message.starts)), ends, Date.now()).ends : undefined;
    return { ...(text ? { text } : {}), ...(end ? { ends: end } : {}) };
  };
  const shown = checked ? problems() : {};
  const begin = (next: Doing) => { change.reset(); setWords(""); setEnds(keptEnd); setChecked(false); setDoing(next); };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || !doing) return;
    setChecked(true);
    const wrong = problems();
    if (wrong.text || wrong.ends) { document.getElementById(`${ids}-${wrong.text ? "text" : "ends"}`)?.focus(); return; }
    const done = doing === "update" ? await send(`update ${id}`, whatFailed.update, "Saved. The update is on the page.", (revision, csrf) => updateMessage(id, words, newEnd ? fieldTime(ends) : "", revision, csrf))
      : doing === "close" ? await send(`close ${id}`, whatFailed.close, "Closed. It stays on the page for 7 days.", (revision, csrf) => closeMessage(id, words, revision, csrf))
      : await send(`remove ${id}`, whatFailed.remove, "Removed from the page.", (revision, csrf) => removeMessage(id, revision, csrf));
    if (!done) return;
    saved.current = true;
    setDoing(undefined);
    if (doing === "remove") onGone();
  };
  const labels = { update: ["Save the update", "Saving…"], close: ["Close the message", "Closing…"], remove: ["Remove it", "Removing…"] } as const;
  return <SettingRow title={messageTitle(message)} testId="status-page-message" data-state={message.state} state={messageState(message)} below={<>
    <ul role="list" className="flex min-w-0 flex-col gap-2 text-sm">
      {newestFirst(message).map((entry, i) => <li key={i} className="min-w-0"><div dir="auto" className="max-w-prose min-w-0 text-start whitespace-pre-line wrap-anywhere">{entry.text}</div><span className="text-xs text-muted-foreground">{when(entry.at)}</span></li>)}
    </ul>
    {doing && <form ref={form} className="flex min-w-0 flex-col gap-4" onSubmit={(event) => void submit(event)} noValidate data-testid={`status-page-${doing}-form`}>
      {doing === "remove" ? <p className="max-w-prose text-sm">Visitors can no longer read it, and it cannot be brought back. To say that it is over, close it instead.</p> : <FieldGroup className="gap-4">
        <TextField id={`${ids}-text`} label={doing === "update" ? "What is new" : "What to say at the end (optional)"} hint={doing === "update" ? "It goes above what you wrote before, with the time." : "For example what was wrong, and that it works again."} value={words} problem={shown.text} busy={busy} onChange={setWords} testId="status-page-text" />
        {doing === "update" && message.kind === "maintenance" && <div className="flex flex-col gap-2"><TimeField id={`${ids}-ends`} label="Ends" value={ends} problem={shown.ends} busy={busy} onChange={setEnds} testId="status-page-ends" /><p className="text-sm text-muted-foreground">{clockHint}</p></div>}
      </FieldGroup>}
      <div className="flex flex-wrap items-center gap-2">
        <BusyButton type="submit" variant={doing === "remove" ? "destructive" : "default"} busy={change.busy === `${doing} ${id}`} busyLabel={labels[doing][1]} data-testid="status-page-save">{labels[doing][0]}</BusyButton>
        <Button type="button" variant="outline" disabled={busy} onClick={() => { change.reset(); setDoing(undefined); }} data-testid="status-page-cancel">Cancel</Button>
      </div>
    </form>}
    {trouble([`update ${id}`, `close ${id}`, `remove ${id}`])}
  </>}>
    {!doing && <div className="flex flex-wrap gap-2">
      {!closed && <Button ref={button} type="button" variant="outline" disabled={busy} onClick={() => begin("update")} data-testid="status-page-update">Write an update</Button>}
      {!isFinished(message) && <Button type="button" variant="outline" disabled={busy} onClick={() => begin("close")} data-testid="status-page-close">Close</Button>}
      <Button ref={closed ? button : undefined} type="button" variant="ghost" disabled={busy} onClick={() => begin("remove")} data-testid="status-page-remove">Remove</Button>
    </div>}
  </SettingRow>;
}

function PageRow({ data, change, onSwitch, trouble }: { data: StatusSettings; change: Change; onSwitch: (on: boolean) => void; trouble: (names: string[]) => React.ReactNode }) {
  const ids = useId();
  const address = pageAddress(window.location.origin);
  const says = !data.checked_at ? "The services are being checked." : `It says: ${summaryOf(data.groups).words}.`;
  return <SettingRow title="A page anyone can open" state={<span data-testid="status-page-state">{data.enabled ? `On. ${says}` : "Off. Its address answers as one that does not exist."}</span>} below={<>
    {data.enabled && <div className="flex min-w-0 flex-col gap-3">
      {address
        ? <p className="text-sm">Give customers this address: <bdi dir="ltr" translate="no" className="font-mono wrap-anywhere" data-testid="status-page-address">{address}</bdi></p>
        : <p className="max-w-prose text-sm" data-testid="status-page-local">You opened the panel on the server itself. Customers open the page at your panel's own address, with <bdi dir="ltr" translate="no" className="font-mono">{pagePath}</bdi> at the end.</p>}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="outline" nativeButton={false} render={<a href={pagePath} target="_blank" rel="noopener noreferrer" />} data-testid="status-page-open"><ExternalLink aria-hidden="true" />Open the page<span className="sr-only"> (opens in a new tab)</span></Button>
        {address && <CopyButton text={address} label="Copy the address" testId="status-page-copy" />}
      </div>
    </div>}
    <Disclosure label="What the page shows, and when it is down too" testId="status-page-help">
      <p>It lists the services this server offers, such as Websites and Email, and says of each that it works, has a problem or is not known, and since when. It names no website, customer, program or address.</p>
      <p>It runs on this server. When the whole server is down, so is the page, and it cannot say so. For that, let an uptime checker that runs somewhere else ask for one of your websites every few minutes and tell you; if customers should read about it, keep a page there too.</p>
    </Disclosure>
    {trouble(["switch"])}
    <SavedLine testId="status-page-switched" text={change.said("switch")} />
  </>}>
    <div className="flex items-center gap-2">
      <Switch id={`${ids}-on`} checked={data.enabled} disabled={Boolean(change.busy)} aria-busy={change.busy === "switch"} onCheckedChange={onSwitch} data-testid="status-page-on" />
      <FieldLabel htmlFor={`${ids}-on`}>Show the page</FieldLabel>
    </div>
  </SettingRow>;
}

export function StatusPageSettings() {
  const { viewer } = useShell();
  const allowed = viewer.can(readRoute);
  const load = useCallback((signal: AbortSignal) => getStatusSettings({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<StatusSettings>(undefined, load, whatFailed.read, allowed);
  const change = useChange<string>();
  // Just turned on, the page has no reading yet: ask again until it has.
  const awaiting = Boolean(data?.enabled && !data.checked_at && !change.busy && !problem);
  useEffect(() => {
    if (!awaiting) return;
    const controller = new AbortController();
    const timer = window.setInterval(() => void load(controller.signal).then((read) => { if (!controller.signal.aborted) replace(read); }, () => { /* The next one may answer. */ }), 3000);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [awaiting, load, replace]);
  const [stale, setStale] = useState(false);
  const [writing, setWriting] = useState(false);
  const write = useRef<HTMLButtonElement>(null);
  // The button that was pressed goes away with the form or the message, and
  // so would the keyboard's place: it goes on to the one that stays.
  const pressedGone = useRef(false);
  useEffect(() => {
    if (change.busy || !pressedGone.current) return;
    pressedGone.current = false;
    const active = document.activeElement;
    if (!active || active === document.body || active.id === "panel-main") write.current?.focus();
  });
  if (!allowed) return null;

  const csrf = viewer.session?.csrf_token ?? "";
  const send: Send = async (name, what, said, work) => {
    if (!data) return false;
    setStale(false);
    return change.run(name, what, () => work(data.revision, csrf).catch((error: unknown) => { setStale(error instanceof StatusPageError && error.stale); throw error; }), (saved) => { replace(saved); return said; });
  };
  const reload = () => { change.reset(); setStale(false); pressedGone.current = !writing; retry(); };
  // What went wrong, in the row where it was tried. The form keeps its words.
  const trouble = (names: string[]) => {
    const failed = names.map((name) => change.failed(name)).find(Boolean);
    return failed && <ProblemAlert problem={failed} testId="status-page-save-problem">
      {stale && <Button type="button" variant="outline" size="sm" onClick={reload} data-testid="status-page-load-saved"><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
    </ProblemAlert>;
  };
  const doneWriting = () => { setWriting(false); pressedGone.current = true; };
  const hint = data?.messages.length ? "" : data?.enabled ? "None on the page." : "None. You can write one before you turn the page on.";

  return <section id="status-page" aria-labelledby="status-page-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="status-page-settings">
    <SectionHeader id="status-page-heading" title="Status page" tabIndex={-1}>A page that says whether this server's services work now, and what you write about a problem or planned maintenance. Nobody has to sign in to read it.</SectionHeader>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="status-page-problem" />}
    {!data && !problem && <div role="status" aria-label="Loading the status page's settings…"><Skeleton className="h-16 w-full" /></div>}
    {data && <SettingRows labelledBy="status-page-heading">
      <PageRow data={data} change={change} trouble={trouble} onSwitch={(on) => void send("switch", whatFailed.switch, on ? "Saved. Anyone can open the page now." : "Saved. The page is off.", (revision, token) => switchStatusPage(on, revision, token))} />
      <SettingRow title={writing ? "Write a message" : "Messages"} state={!writing && hint} below={<>
        {writing && <WriteForm busy={change.busy} send={send} onDone={doneWriting} />}
        {trouble(["write"])}
        <SavedLine testId="status-page-status" text={change.said((name) => name !== "switch")} />
      </>}>
        {!writing && <Button ref={write} type="button" variant="outline" disabled={Boolean(change.busy)} onClick={() => { change.reset(); setWriting(true); }} data-testid="status-page-write">Write a message</Button>}
      </SettingRow>
      {data.messages.map((message) => <MessageRow key={message.id} message={message} change={change} send={send} trouble={trouble} onGone={() => { pressedGone.current = true; }} />)}
    </SettingRows>}
  </section>;
}
