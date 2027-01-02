import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { CircleAlert, CircleCheck, Clock, RefreshCw, Send, TriangleAlert } from "lucide-react";
import { CopyButton } from "@/BackupParts";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { RowItem, RowMenu } from "@/components/row-menu";
import { SectionHeader } from "@/components/section-header";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { formatDateTime } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { addProgram, changeProgram, deliveryWords, draftProblems, eventName, getPrograms, groupsFor, maxName, programNotes, programState, readRoute, removeProgram, replaceSecret, sendTest, testWords, WebhooksError, whatFailed } from "@/lib/webhooks-api";
import type { Delivery, Draft, DraftField, Program, Programs } from "@/lib/webhooks-api";
import { useShell } from "@/shell/context";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { BusyButton } from "@/websites/busy-button";
import { useChange, useRead } from "@/websites/state";

// Settings, Tell other programs: the addresses of an admin's other programs,
// what each is told of, and how the last messages went. Admins only: the
// routes are adminOnly, so a customer and an admin viewing as one never get
// the section. An address and a secret are shown while they are typed or just
// made, and never again. The words, the rules and the requests are
// lib/webhooks-api.ts.

const when = (at: string) => formatDateTime(at, "auto");

type Change = ReturnType<typeof useChange<string>>;
// Sends one change; the answer is the whole list, which takes the place of
// what was shown.
type Ask = (name: string, what: string, work: (revision: number, csrf: string) => Promise<Programs>, said: (data: Programs) => string) => Promise<Programs | undefined>;
type Trouble = (names: string[]) => ReactNode;

function ProgramForm({ program, events, revision, busy, refused, onSave, onCancel }: { program?: Program; events: string[]; revision: number; busy: boolean; refused?: { field: DraftField; why: string }; onSave: (draft: Draft, from: number) => void; onCancel: () => void }) {
  const ids = useId();
  // The form shows what was saved when it opened, and a save of it names that
  // revision: what is read again since (the header's refresh) may be another
  // admin's change, which must be refused (409) and not replaced.
  const [from] = useState(revision);
  const [draft, setDraft] = useState<Draft>(() => program ? { name: program.name, address: "", events: program.events, on: program.on } : { name: "", address: "", events: [], on: true });
  const [checked, setChecked] = useState(false);
  const { form } = useRowForm(true);
  const set = (part: Partial<Draft>) => setDraft((was) => ({ ...was, ...part }));
  const found = draftProblems(draft, Boolean(program));
  const why = (field: DraftField) => (checked ? found[field] : undefined) ?? (refused?.field === field ? refused.why : undefined);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setChecked(true);
    const first = (["name", "address", "events"] as const).find((field) => found[field]);
    if (first) { document.getElementById(`${ids}-${first}`)?.focus(); return; }
    onSave(draft, from);
  };
  const tick = (event: string, on: boolean) => set({ events: events.filter((one) => one === event ? on : draft.events.includes(one)) });
  const all = draft.events.length === events.length;
  return <form ref={form} className="flex min-w-0 flex-col gap-4" onSubmit={submit} noValidate data-testid="program-form">
    <FieldGroup className="gap-4">
      <Field data-invalid={why("name") ? true : undefined} className="max-w-md">
        <FieldLabel htmlFor={`${ids}-name`}>Name</FieldLabel>
        <Input id={`${ids}-name`} value={draft.name} maxLength={maxName * 2} autoComplete="off" readOnly={busy} placeholder="Billing" onChange={(event) => set({ name: event.target.value })}
          aria-invalid={why("name") ? true : undefined} aria-describedby={why("name") ? `${ids}-name-error` : undefined} data-testid="program-name" />
        {why("name") && <FieldError id={`${ids}-name-error`} data-testid="program-name-error"><span className="sr-only">Error: </span>{why("name")}</FieldError>}
      </Field>
      <Field data-invalid={why("address") ? true : undefined} className="max-w-md">
        <FieldLabel htmlFor={`${ids}-address`}>{program ? "New address (optional)" : "Address"}</FieldLabel>
        <Input id={`${ids}-address`} type="url" inputMode="url" autoComplete="off" spellCheck={false} dir="ltr" placeholder="https://" value={draft.address} readOnly={busy} onChange={(event) => set({ address: event.target.value })}
          aria-invalid={why("address") ? true : undefined} aria-describedby={`${ids}-address-hint${why("address") ? ` ${ids}-address-error` : ""}`} data-testid="program-address" />
        <FieldDescription id={`${ids}-address-hint`}>{program ? `Leave it empty to keep the one at ${program.host}.` : "The program gives it to you, often as its webhook address. It starts with https:// and is not shown again once saved."}</FieldDescription>
        {why("address") && <FieldError id={`${ids}-address-error`} data-testid="program-address-error"><span className="sr-only">Error: </span>{why("address")}</FieldError>}
      </Field>
      <div id={`${ids}-events`} role="group" aria-labelledby={`${ids}-events-label`} aria-describedby={why("events") ? `${ids}-events-error` : undefined} tabIndex={-1} className="flex min-w-0 flex-col gap-3 outline-none" data-testid="program-events">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span id={`${ids}-events-label`} className="text-sm font-medium">Tell it when</span>
          <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => set({ events: all ? [] : events })} data-testid="program-all">{all ? "Untick all" : "Tick all"}</Button>
        </div>
        <div className="grid gap-4 sm:grid-cols-3">
          {groupsFor(events).map((group) => <FieldSet key={group.label} className="gap-1">
            <FieldLegend variant="label" className="text-muted-foreground">{group.label}</FieldLegend>
            {group.events.map(([event, label]) => <label key={event} className="flex min-h-9 items-center gap-2 text-sm pointer-coarse:min-h-11">
              <Checkbox checked={draft.events.includes(event)} disabled={busy} onCheckedChange={(on) => tick(event, on)} data-testid={`program-event-${event}`} />{label}
            </label>)}
          </FieldSet>)}
        </div>
        {why("events") && <FieldError id={`${ids}-events-error`} data-testid="program-events-error"><span className="sr-only">Error: </span>{why("events")}</FieldError>}
      </div>
      <div className="flex flex-col gap-1">
        <div className="flex items-center gap-2">
          <Switch id={`${ids}-on`} checked={draft.on} disabled={busy} onCheckedChange={(on) => set({ on })} data-testid="program-on" />
          <FieldLabel htmlFor={`${ids}-on`}>Tell this program</FieldLabel>
        </div>
        {program?.on && !draft.on && program.waiting > 0 && <p className="text-sm text-muted-foreground" data-testid="program-off-hint">What waits to be sent to it is thrown away.</p>}
      </div>
    </FieldGroup>
    <div className="flex flex-wrap items-center gap-2">
      <BusyButton type="submit" busy={busy} busyLabel="Saving…" data-testid="program-save">{program ? "Save" : "Add it"}</BusyButton>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel} data-testid="program-cancel">Cancel</Button>
    </div>
  </form>;
}

// The secret, in the one answer that holds it.
function SecretOnce({ secret, replaced, onDone }: { secret: string; replaced: boolean; onDone: () => void }) {
  const id = useId();
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => { field.current?.focus(); }, []);
  return <Alert variant="info" role="status" data-testid="program-secret">
    <AlertTitle>Put this secret into the program now</AlertTitle>
    <AlertDescription className="flex min-w-0 flex-col gap-3">
      <p>The program checks with it that a message is from this panel. It is shown only now. If it is lost, make a new one with “Replace the secret”.{replaced && " For 24 hours messages are signed with the one before too."}</p>
      <Field className="max-w-xl">
        <FieldLabel htmlFor={id}>Signing secret</FieldLabel>
        <Input id={id} ref={field} readOnly dir="ltr" translate="no" spellCheck={false} autoComplete="off" className="bg-card font-mono" value={secret} onFocus={(event) => event.currentTarget.select()} data-testid="program-secret-value" />
      </Field>
      <div className="flex flex-wrap items-center gap-2">
        <CopyButton text={secret} label="Copy the secret" testId="program-secret-copy" />
        <Button type="button" onClick={onDone} data-testid="program-secret-done">Done</Button>
      </div>
    </AlertDescription>
  </Alert>;
}

type Doing = "change" | "secret" | "remove";

function ProgramRow({ program, data, change, ask, trouble, refused, secret, onSecret, doing, setDoing, onGone }: { program: Program; data: Programs; change: Change; ask: Ask; trouble: Trouble; refused?: { field: DraftField; why: string }; secret?: { value: string; replaced: boolean }; onSecret: (secret?: string) => void; doing?: Doing; setDoing: (doing?: Doing) => void; onGone: () => void }) {
  const { id } = program;
  const { form, button } = useRowForm(doing === "secret" || doing === "remove");
  const [arrived, setArrived] = useState(true);
  const busy = Boolean(change.busy);
  const names = { change: `change ${id}`, secret: `secret ${id}`, remove: `remove ${id}`, test: `test ${id}` };
  const begin = (next: Doing) => { change.reset(); setDoing(next); };
  const stop = () => { change.reset(); setDoing(undefined); requestAnimationFrame(() => button.current?.focus()); };
  const save = async (draft: Draft, from: number) => {
    if (await ask(names.change, whatFailed.change, (_, csrf) => changeProgram(id, draft, from, csrf), () => "Saved.")) { setDoing(undefined); requestAnimationFrame(() => button.current?.focus()); }
  };
  const confirm = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    if (doing === "remove") {
      if (await ask(names.remove, whatFailed.remove, (revision, csrf) => removeProgram(id, revision, csrf), () => `${program.name} was removed.`)) onGone();
      return;
    }
    const answer = await ask(names.secret, whatFailed.secret, (revision, csrf) => replaceSecret(id, revision, csrf), () => "");
    if (answer) { setDoing(undefined); onSecret(answer.secret); }
  };
  const test = () => void ask(names.test, whatFailed.test, (_, csrf) => sendTest(id, csrf), (answer) => { const words = testWords(answer, id); setArrived(words.arrived); return words.text; });
  return <SettingRow title={<bdi>{program.name}</bdi>} state={<span data-testid="program-state">{programState(program, data.events)}</span>} testId="program" data-program={id} below={<>
    {!doing && program.on && programNotes(program, data.most_waiting, new Date(), when).map((note) => <p key={note.text} className="flex max-w-prose min-w-0 items-start gap-2 text-sm wrap-anywhere" data-testid="program-note">
      {note.bad ? <TriangleAlert className="size-4 shrink-0 translate-y-0.5 text-warning" aria-hidden="true" /> : <Clock className="size-4 shrink-0 translate-y-0.5 text-muted-foreground" aria-hidden="true" />}{note.text}
    </p>)}
    {secret && <SecretOnce secret={secret.value} replaced={secret.replaced} onDone={() => { onSecret(undefined); requestAnimationFrame(() => button.current?.focus()); }} />}
    {doing === "change" && <ProgramForm program={program} events={data.events} revision={data.revision} busy={busy} refused={refused} onSave={(draft, from) => void save(draft, from)} onCancel={stop} />}
    {(doing === "secret" || doing === "remove") && <form ref={form} className="flex min-w-0 flex-col gap-4" onSubmit={(event) => void confirm(event)} data-testid={`program-${doing}-form`}>
      <p className="max-w-prose text-sm">{doing === "remove"
        ? `The panel stops telling ${program.name}, and forgets its address and secret${program.waiting ? ` and the ${program.waiting === 1 ? "event" : `${program.waiting} events`} waiting for it` : ""}. To stop for a while only, turn it off under Change.`
        : "You get a new secret to put into the program. For 24 hours messages are signed with the one before too, so nothing is lost while you change it."}</p>
      <div className="flex flex-wrap items-center gap-2">
        <BusyButton type="submit" variant={doing === "remove" ? "destructive" : "default"} busy={change.busy === names[doing]} busyLabel={doing === "remove" ? "Removing…" : "Replacing…"} data-testid="program-confirm">{doing === "remove" ? "Remove it" : "Replace the secret"}</BusyButton>
        <Button type="button" variant="outline" disabled={busy} onClick={stop} data-testid="program-cancel">Cancel</Button>
      </div>
    </form>}
    {trouble(Object.values(names))}
    <SavedLine testId="program-said" saved={change.last !== names.test || arrived} text={change.said((name) => Object.values(names).includes(name))} />
  </>}>
    {!doing && <div className="flex flex-wrap items-center gap-2">
      <BusyButton type="button" variant="outline" busy={change.busy === names.test} busyLabel="Sending…" disabled={busy} onClick={test} data-testid="program-test"><Send aria-hidden="true" data-icon="inline-start" />Send a test</BusyButton>
      <Button ref={button} type="button" variant="outline" disabled={busy} onClick={() => begin("change")} data-testid="program-change">Change</Button>
      <RowMenu label={`More for ${program.name}`} disabled={busy} testId="program-more">
        <RowItem onClick={() => begin("secret")} testId="program-replace-secret">Replace the secret</RowItem>
        <RowItem danger onClick={() => begin("remove")} testId="program-remove">Remove</RowItem>
      </RowMenu>
    </div>}
  </SettingRow>;
}

const deliveryIcon = {
  arrived: <CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />,
  waiting: <Clock className="size-4 shrink-0 translate-y-0.5 text-muted-foreground" aria-hidden="true" />,
  failed: <CircleAlert className="size-4 shrink-0 translate-y-0.5 text-destructive" aria-hidden="true" />,
};

function Deliveries({ deliveries, programs }: { deliveries: Delivery[]; programs: Program[] }) {
  return <ul role="list" className="flex max-h-96 min-w-0 flex-col divide-y divide-border overflow-y-auto" tabIndex={0} aria-label="Last messages" data-testid="program-deliveries">
    {deliveries.map((d) => {
      const words = deliveryWords(d, when);
      return <li key={`${d.webhook_id} ${d.id}`} className="flex min-w-0 items-start gap-2 py-2 text-sm" data-state={words.state} data-testid="program-delivery">
        {deliveryIcon[words.state]}
        <div className="min-w-0 wrap-anywhere">
          <div className="text-foreground">{eventName(d.event)}{d.subject && <>: <bdi translate="no">{d.subject}</bdi></>}</div>
          <div className="text-muted-foreground"><span className="tabular-nums">{when(d.at)}</span>, to <bdi>{programs.find((p) => p.id === d.webhook_id)?.name}</bdi>. {words.result} {words.next}</div>
        </div>
      </li>;
    })}
  </ul>;
}

export function TellPrograms() {
  const { viewer } = useShell();
  const allowed = viewer.can(readRoute);
  const load = useCallback((signal: AbortSignal) => getPrograms({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<Programs>(undefined, load, whatFailed.read, allowed);
  const change = useChange<string>();
  const [adding, setAdding] = useState(false);
  const [doing, setDoing] = useState<{ id: string; what: Doing }>();
  const [secret, setSecret] = useState<{ id: string; value: string; replaced: boolean }>();
  const [refusal, setRefusal] = useState<WebhooksError>();
  const add = useRef<HTMLButtonElement>(null);
  useLeaveGuard(secret !== undefined, "Leave this page? The signing secret is shown only once.");
  // While something waits, look again, but never under an open form: what it
  // says would change while it is filled in.
  const looking = Boolean(data?.webhooks.some((p) => p.waiting > 0)) && !change.busy && !adding && !doing && !problem;
  useEffect(() => {
    if (!looking) return;
    const controller = new AbortController();
    const timer = window.setInterval(() => void load(controller.signal).then((read) => { if (!controller.signal.aborted) replace(read); }, () => { /* The next one may answer. */ }), 15000);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [looking, load, replace]);
  if (!allowed) return null;

  const csrf = viewer.session?.csrf_token ?? "";
  const ask: Ask = async (name, what, work, said) => {
    if (!data) return undefined;
    setRefusal(undefined);
    let answer: Programs | undefined;
    const done = await change.run(name, what, () => work(data.revision, csrf).catch((error: unknown) => { if (error instanceof WebhooksError) setRefusal(error); throw error; }),
      // The secret goes to the one place that shows it, and not into the list.
      (got) => { answer = got; replace({ ...got, secret: "" }); return said(got); });
    return done ? answer : undefined;
  };
  const reload = () => { change.reset(); setRefusal(undefined); setDoing(undefined); setAdding(false); retry(); };
  const trouble: Trouble = (names) => {
    const failed = names.map((name) => change.failed(name)).find(Boolean);
    return failed && <ProblemAlert problem={failed} testId="program-problem">
      {refusal?.stale && <Button type="button" variant="outline" size="sm" onClick={reload} data-testid="program-load-saved"><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
    </ProblemAlert>;
  };
  const refused = refusal?.field ? { field: refusal.field, why: refusal.why } : undefined;
  const closeAdd = () => { setAdding(false); requestAnimationFrame(() => add.current?.focus()); };
  const saveNew = async (draft: Draft) => {
    const before = new Set(data?.webhooks.map((p) => p.id));
    const answer = await ask("add", whatFailed.add, (revision, token) => addProgram(draft, revision, token), () => "");
    const made = answer?.webhooks.find((p) => !before.has(p.id));
    if (!answer || !made) return;
    setAdding(false);
    setSecret({ id: made.id, value: answer.secret, replaced: false });
  };
  const full = data !== undefined && data.webhooks.length >= data.most;
  const none = data?.webhooks.length === 0;

  return <section id="tell-programs" aria-labelledby="tell-programs-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="tell-programs">
    <SectionHeader id="tell-programs-heading" title="Tell other programs" tabIndex={-1}>The panel can tell a program of yours, such as billing, chat or automation, when something happens to a website or a customer.</SectionHeader>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="tell-programs-problem" />}
    {!data && !problem && <div role="status" aria-label="Loading the programs…"><Skeleton className="h-16 w-full" /></div>}
    {data && <SettingRows labelledBy="tell-programs-heading">
      {data.webhooks.map((program) => <ProgramRow key={program.id} program={program} data={data} change={change} ask={ask} trouble={trouble} refused={refused}
        secret={secret?.id === program.id ? secret : undefined} onSecret={(value) => setSecret(value ? { id: program.id, value, replaced: true } : undefined)}
        doing={doing?.id === program.id ? doing.what : undefined} setDoing={(what) => { setRefusal(undefined); setAdding(false); setDoing(what && { id: program.id, what }); }} onGone={() => { setDoing(undefined); requestAnimationFrame(() => add.current?.focus()); }} />)}
      <SettingRow title={adding ? "Add a program" : none ? "Programs" : "Another program"} testId="program-add-row"
        state={!adding && (none ? "No program is told of anything yet." : full ? `There are ${data.most}, which is the most. Remove one to add another.` : `${data.webhooks.length} of ${data.most}.`)} below={<>
          {adding && <ProgramForm events={data.events} revision={data.revision} busy={change.busy === "add"} refused={refused} onSave={(draft) => void saveNew(draft)} onCancel={() => { change.reset(); closeAdd(); }} />}
          {trouble(["add"])}
          <SavedLine testId="program-status" text={change.said((name) => name.startsWith("remove "))} />
          {!data.queue_saved && <p className="flex max-w-prose items-start gap-2 text-sm" data-testid="program-unsaved"><TriangleAlert className="size-4 shrink-0 translate-y-0.5 text-warning" aria-hidden="true" />The events that wait could not be written to the disk. They are still sent, but are lost if the panel stops. Check that the server has free disk space.</p>}
          <Disclosure label="What a program gets, and how it knows it is from here" testId="program-help">
            <p>A short message: what happened, when, the website&apos;s domain, the customer&apos;s username and who did it (an admin, a customer, an API token or the panel itself). Never a password, an email address, a link or a file path.</p>
            <p>Each message is signed as the Standard Webhooks specification says, which many programs know. “How a program checks the signature” in the installation guide shows how, with an example.</p>
            <p>A message that does not arrive is tried 5 more times, over about 11 hours. The same message may come twice; its webhook-id is then the same.</p>
          </Disclosure>
        </>}>
        {!adding && !full && <Button ref={add} type="button" variant="outline" disabled={Boolean(change.busy)} onClick={() => { change.reset(); setRefusal(undefined); setDoing(undefined); setAdding(true); }} data-testid="program-add">Add a program</Button>}
      </SettingRow>
      {data.deliveries.length > 0 && <div className="py-4"><Disclosure label={`Last messages (${data.deliveries.length})`} bodyClassName="max-w-none ps-0" testId="program-last">
        <Deliveries deliveries={data.deliveries} programs={data.webhooks} />
      </Disclosure></div>}
    </SettingRows>}
  </section>;
}
