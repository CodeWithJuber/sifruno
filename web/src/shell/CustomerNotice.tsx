import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Megaphone, RefreshCw } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { dateLabel } from "@/lib/api";
import { CustomerNoticeError, firstStay, getCustomerNotice, noticeProblem, noticeState, noticeWritten, readRoute, removeCustomerNotice, saveCustomerNotice, saveRoute, stayChoices, untilFor, whatFailed } from "@/lib/customer-notice";
import type { CustomerNotice as Notice, Stay } from "@/lib/customer-notice";
import { cleanNote, noteCount } from "@/lib/website-note";
import { hostLabel } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { BusyButton } from "@/websites/busy-button";
import { useChange, useHostName, useRead } from "@/websites/state";
import { t, tx } from "@/lib/i18n";

// The notice an admin writes to every customer: what a customer sees on its
// Home and on a website's Overview, and the admin's form on Settings. The
// rules, the words and the requests are lib/customer-notice.ts.

// The notice as a customer reads it: the host's own words, as text with its
// line breaks, in their own direction.
function NoticeBox({ text, changedAt, hostName, testId }: { text: string; changedAt?: string; hostName?: string; testId: string }) {
  const title = useId();
  return <Alert variant="info" role="note" aria-labelledby={title} data-testid={testId}>
    <Megaphone aria-hidden="true" />
    <AlertTitle id={title} className="wrap-anywhere">{tx("Notice from {host}", { host: hostName ? <bdi key="host" translate="no">{t("{name} (your host)", { name: hostName })}</bdi> : t("your host") })}</AlertTitle>
    <AlertDescription className="flex min-w-0 flex-col gap-1 text-foreground">
      <span dir="auto" className="block max-w-prose min-w-0 text-start whitespace-pre-line wrap-anywhere" data-testid={`${testId}-text`}>{text}</span>
      {changedAt && <span className="text-xs text-muted-foreground">{dateLabel(changedAt)}</span>}
    </AlertDescription>
  </Alert>;
}

// For a customer's session, and an admin viewing as one. Nothing when there
// is none or it could not be read: a customer can do nothing about that.
export function CustomerNotice() {
  const { viewer } = useShell();
  const hostName = useHostName();
  const load = useCallback((signal: AbortSignal) => getCustomerNotice({ signal }), []);
  const { data } = useRead<Notice>(undefined, load, whatFailed.read, viewer.restricted && viewer.can(readRoute));
  if (!viewer.restricted || !data?.shown || !data.text) return null;
  return <NoticeBox text={data.text} changedAt={data.changed_at} hostName={hostName} testId="customer-notice" />;
}

// Settings, Notice to customers: what they see now, and on press the form.
export function CustomerNoticeSettings() {
  const ids = useId();
  const { viewer, hostContact } = useShell();
  const allowed = viewer.can(saveRoute);
  const load = useCallback((signal: AbortSignal) => getCustomerNotice({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<Notice>(undefined, load, whatFailed.read, allowed);
  const [words, setWords] = useState("");
  const [stay, setStay] = useState<Stay>("3");
  const [checked, setChecked] = useState(false);
  const [open, setOpen] = useState(false);
  // The notice the form was opened on, or that was loaded into it after
  // someone else's save: a save names its revision, not the newest one read.
  const [from, setFrom] = useState<Notice>();
  const [stale, setStale] = useState(false);
  const loadSaved = useRef(false);
  const field = useRef<HTMLTextAreaElement>(null);
  const change = useChange<"save" | "remove">();
  const focus = useRowForm(open);
  const fill = (notice: Notice) => { setFrom(notice); setWords(notice.text); setStay(firstStay(notice)); setChecked(false); setStale(false); };
  // The button that was pressed goes away with the notice, and so would the
  // keyboard's place: it goes on to the one that stays.
  const pressedGone = useRef(false);
  useEffect(() => {
    if (change.busy || !pressedGone.current) return;
    pressedGone.current = false;
    const active = document.activeElement;
    if (!active || active === document.body || active.id === "panel-main") (open ? field : focus.button).current?.focus();
  });
  useEffect(() => {
    if (!data || !loadSaved.current) return;
    loadSaved.current = false;
    fill(data);
  }, [data]);
  if (!allowed) return null;

  const csrf = viewer.session?.csrf_token ?? "";
  const wrong = noticeProblem(words);
  const shownWrong = checked || cleanNote(words) !== "" ? wrong : "";
  const begin = () => { if (!data) return; change.reset(); fill(data); setOpen(true); };
  const cancel = () => { change.reset(); setStale(false); setOpen(false); };
  const noteStale = (error: unknown) => { if (error instanceof CustomerNoticeError) setStale(error.stale); throw error; };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (change.busy || !from) return;
    setChecked(true); setStale(false);
    if (wrong) { field.current?.focus(); return; }
    await change.run("save", whatFailed.save, () => saveCustomerNotice(words, untilFor(stay, from, Date.now()), from.revision, csrf).catch(noteStale), (saved) => {
      replace(saved); setOpen(false);
      return "Saved. Customers see it now.";
    });
  };
  const takeDown = () => data && void change.run("remove", whatFailed.remove, () => removeCustomerNotice(data.revision, csrf).catch(noteStale), (saved) => {
    replace(saved);
    pressedGone.current = true;
    return "Taken down. Customers no longer see it.";
  });
  const reload = () => { loadSaved.current = open; pressedGone.current = true; change.reset(); setStale(false); retry(); };

  const failure = change.failed("save") ?? change.failed("remove");
  return <section id="customer-notice" aria-labelledby="customer-notice-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="customer-notice-settings">
    <SectionHeader id="customer-notice-heading" title="Notice to customers" tabIndex={-1}>One message that every customer sees in its panel, such as planned maintenance or a holiday.</SectionHeader>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="customer-notice-problem" />}
    {!data && !problem && <div role="status" aria-label="Loading the notice to customers…"><Skeleton className="h-16 w-full" /></div>}
    {data && <SettingRows labelledBy="customer-notice-heading">
      <SettingRow title={!open ? "In your customers' panels" : from?.text ? "Change the notice" : "Write a notice"} state={!open && <span data-testid="customer-notice-state">{noticeState(data, dateLabel(data.until))}</span>} below={<>
        {!open && data.text && <div className="flex min-w-0 flex-col gap-2">
          <NoticeBox text={data.text} changedAt={data.changed_at} hostName={hostContact?.name || undefined} testId="customer-notice-preview" />
          <span className="text-xs text-muted-foreground wrap-anywhere" data-testid="customer-notice-written">{noticeWritten(data)}</span>
        </div>}
        {open && <form ref={focus.form} className="flex min-w-0 flex-col gap-4" onSubmit={(event) => void submit(event)} noValidate data-testid="customer-notice-form">
          <FieldGroup className="gap-4">
            <Field data-invalid={shownWrong ? true : undefined}>
              <FieldLabel htmlFor={`${ids}-text`}>Notice</FieldLabel>
              <Textarea ref={field} id={`${ids}-text`} dir="auto" rows={5} className="max-h-[40dvh] min-h-28" value={words} readOnly={Boolean(change.busy)} onChange={(event) => { loadSaved.current = false; setWords(event.target.value); }}
                aria-invalid={shownWrong ? true : undefined} aria-describedby={`${ids}-hint ${ids}-count${shownWrong ? ` ${ids}-error` : ""}`} data-testid="customer-notice-field" />
              <FieldDescription id={`${ids}-hint`}>They read it on their Home and on each website's Overview.</FieldDescription>
              <div id={`${ids}-count`} className="text-xs text-muted-foreground tabular-nums">{noteCount(words)}</div>
              {shownWrong && <FieldError id={`${ids}-error`} data-testid="customer-notice-error"><span className="sr-only">Error: </span>{shownWrong}</FieldError>}
            </Field>
            <Field>
              <FieldLabel htmlFor={`${ids}-stay`}>How long it stays</FieldLabel>
              <NativeSelect id={`${ids}-stay`} className="w-full max-w-xs" value={stay} disabled={Boolean(change.busy)} onChange={(event) => setStay(event.target.value as Stay)} data-testid="customer-notice-stay">
                {stayChoices(from, dateLabel(from?.until ?? "")).map((choice) => <NativeSelectOption key={choice.value} value={choice.value}>{choice.label}</NativeSelectOption>)}
              </NativeSelect>
            </Field>
          </FieldGroup>
          <div className="flex flex-wrap items-center gap-2">
            <BusyButton type="submit" busy={change.busy === "save"} busyLabel="Saving…" data-testid="customer-notice-save">Show to customers</BusyButton>
            <Button type="button" variant="outline" disabled={Boolean(change.busy)} onClick={cancel} data-testid="customer-notice-cancel">Cancel</Button>
          </div>
        </form>}
        {failure && <ProblemAlert problem={failure} testId="customer-notice-save-problem">
          {stale && <Button type="button" variant="outline" size="sm" onClick={reload} data-testid="customer-notice-load-saved"><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
        </ProblemAlert>}
        {stale && open && <div className="text-sm text-muted-foreground">Loading what is saved replaces what you wrote here.</div>}
        <SavedLine testId="customer-notice-status" text={change.notice} />
      </>}>
        {!open && <div className="flex flex-wrap gap-2">
          {data.text && <BusyButton type="button" variant="outline" busy={change.busy === "remove"} busyLabel="Taking it down…" onClick={takeDown} data-testid="customer-notice-remove">{data.shown ? "Take down" : "Remove"}</BusyButton>}
          <Button ref={focus.button} type="button" variant="outline" disabled={Boolean(change.busy)} onClick={begin} data-testid="customer-notice-change">{data.text ? "Change" : "Write a notice"}</Button>
        </div>}
      </SettingRow>
    </SettingRows>}
  </section>;
}
