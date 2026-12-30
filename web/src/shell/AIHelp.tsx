import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { LoaderCircle, RefreshCw, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { AIHelpError, automaticTitle, getSettings, kindChoices, loadModels, problems, readRoute, sameService, saveSettings, turnOff, valuesOf, whatFailed } from "@/lib/aihelp-api";
import type { AIHelp, Kind, Values } from "@/lib/aihelp-api";
import { useShell } from "@/shell/context";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { phpSettingsAnchor } from "@/websites/PhpSettingsSection";
import { useChange, useRead } from "@/websites/state";
import { ProblemAlert } from "@/components/problem-alert";
import { Disclosure } from "@/components/disclosure";
import { SectionHeader } from "@/components/section-header";
import { SettingRow, SettingRows } from "@/components/setting-row";

// Settings, AI help: which service explains a website's error log, or none.
// Off until an admin saves a service here; the form opens on press. Load models is the only thing
// that connects from this form, and it sends nothing about any website. A
// save ends what AI help may do by itself, so the websites it does it on are
// named above the form, open or not.

const spinner = <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />;

export function AIHelpSettings() {
  const { viewer } = useShell();
  const allowed = viewer.can(readRoute);
  const ids = useId();
  const read = useRead<AIHelp>(undefined, (signal) => getSettings({ signal }), whatFailed.read, allowed);
  const change = useChange<"models" | "save" | "off">();
  const [values, setValues] = useState<Values>();
  const [models, setModels] = useState<string[]>([]);
  const [wrong, setWrong] = useState<Partial<Record<string, string>>>({});
  const [confirming, setConfirming] = useState(false);
  const [open, setOpen] = useState(false);
  const focus = useRowForm(open);
  const adopt = useRef(true);
  const saved = read.data;
  useEffect(() => {
    if (!saved || !adopt.current) return;
    adopt.current = false;
    setValues(valuesOf(saved)); setModels([]); setWrong({}); setConfirming(false);
  }, [saved]);

  if (!allowed) return null;
  const busy = Boolean(change.busy);
  const csrf = viewer.session?.csrf_token ?? "";
  // Another service, address or key: the list was of the old one.
  const set = (next: Partial<Values>) => {
    if (!values) return;
    const other = next.kind !== undefined || next.address !== undefined;
    setValues({ ...values, ...next, ...(other ? { model: "" } : {}) });
    if (other || next.key !== undefined) setModels([]);
    setWrong({});
  };
  const check = (withModel: boolean) => {
    const found = problems(values!, saved!, withModel);
    setWrong(found);
    const first = Object.keys(found)[0];
    if (first) document.getElementById(`${ids}-${first}`)?.focus();
    return !first;
  };
  const noted = async <T,>(work: () => Promise<T>): Promise<T> => {
    try { return await work(); } catch (error) {
      if (error instanceof AIHelpError && error.field) setWrong({ [error.field]: error.why });
      throw error;
    }
  };
  const load = () => {
    if (busy || !check(false)) return;
    void change.run("models", whatFailed.models, () => noted(() => loadModels(values!, saved!, csrf)), (list) => {
      setModels(list);
      setValues((v) => v && { ...v, model: list.includes(v.model) ? v.model : "" });
      return list.length ? `${list.length} ${list.length === 1 ? "model" : "models"} loaded. Pick one, then save.` : "The service lists no model. Add one there, then load the list again.";
    });
  };
  const save = (event: FormEvent) => {
    event.preventDefault();
    if (busy || !check(true)) return;
    void change.run("save", whatFailed.save, () => noted(() => saveSettings(values!, saved!, csrf)), (next) => {
      adopt.current = true;
      read.replace(next);
      setOpen(false);
      return `Saved. AI help is on: a website's Logs now offers to explain its errors.`;
    });
  };
  const off = () => {
    if (busy) return;
    void change.run("off", whatFailed.off, () => turnOff(saved!.revision, csrf), (next) => {
      adopt.current = true;
      read.replace(next);
      setOpen(false);
      return "AI help is off and the key is forgotten.";
    });
  };
  const reload = () => { adopt.current = true; change.reset(); read.retry(); };
  // Save and Cancel both close the form; what was typed and not saved, a key
  // above all, is dropped.
  const fill = () => { if (saved) setValues(valuesOf(saved)); setModels([]); setWrong({}); setConfirming(false); change.reset(); };
  const begin = () => { fill(); setOpen(true); };
  const cancel = () => { fill(); setOpen(false); };

  const failure = (name: "models" | "save" | "off") => {
    const failed = change.failed(name);
    return failed && <ProblemAlert problem={failed} testId={`ai-help-${name}-problem`}>
      {failed.status === 409 && <Button type="button" variant="outline" size="sm" onClick={reload}><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
    </ProblemAlert>;
  };
  const error = (field: string) => wrong[field] && <FieldError id={`${ids}-${field}-error`} data-testid={`ai-help-${field}-error`}><span className="sr-only">Error: </span>{wrong[field]}</FieldError>;
  const invalid = (field: string) => wrong[field] ? true : undefined;
  const described = (field: string, hint: boolean) => [hint ? `${ids}-${field}-hint` : "", wrong[field] ? `${ids}-${field}-error` : ""].filter(Boolean).join(" ") || undefined;
  const kept = Boolean(saved && values && saved.key_saved && sameService(values, saved));
  // The saved model is shown before the list is loaded again.
  const offered = values?.model && !models.includes(values.model) ? [values.model, ...models] : models;

  return <section id="ai-help" aria-labelledby="ai-help-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="ai-help">
    <SectionHeader id="ai-help-heading" title="AI help" tabIndex={-1}>A model you choose explains a website's error log.</SectionHeader>
    {read.problem && <ProblemAlert problem={read.problem} onRetry={reload} retrying={read.loading} testId="ai-help-problem" />}
    {!values && !read.problem && <div role="status" aria-label="Loading AI help…"><Skeleton className="h-16 w-full" /></div>}
    {saved && values && <SettingRows labelledBy="ai-help-heading">
      <SettingRow title="Service" state={<span data-testid="ai-help-state">
        {saved.on ? <>On: <bdi translate="no">{saved.service}</bdi>, model <bdi translate="no">{saved.model}</bdi>.</> : "Off. Nothing is sent anywhere."}
      </span>} below={<>
        {saved.automatic.length > 0 && <Alert variant="warning" data-testid="ai-help-automatic">
          <TriangleAlert aria-hidden="true" />
          <AlertDescription className="wrap-anywhere">
            AI help raises PHP limits by itself on {saved.automatic.map((s, i) => <span key={s.account_id}>{i > 0 && ", "}<Link to="/websites/sites/$accountId/settings" params={{ accountId: s.account_id }} hash={phpSettingsAnchor} className="font-medium text-primary underline underline-offset-4"><bdi>{s.domain}</bdi></Link></span>)}. Saving here, or turning AI help off, stops that on {saved.automatic.length === 1 ? "it" : "all of them"}: it was agreed to for the settings as they are now. Turn it on again there afterwards.
          </AlertDescription>
        </Alert>}
        {saved.on && confirming && <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="destructive" disabled={busy} focusableWhenDisabled onClick={off} data-testid="ai-help-off-confirm">{change.busy === "off" ? spinner : null}Turn off and forget the key</Button>
          <Button type="button" variant="outline" disabled={busy} onClick={() => setConfirming(false)}>Keep it on</Button>
        </div>}
        {open && <form ref={focus.form} className="flex min-w-0 max-w-xl flex-col gap-4" onSubmit={save} noValidate aria-label="AI help service" data-testid="ai-help-form">
        <FieldGroup className="gap-4">
          <Field data-invalid={invalid("kind")}>
            <FieldLabel htmlFor={`${ids}-kind`}>Service</FieldLabel>
            <NativeSelect id={`${ids}-kind`} value={values.kind} disabled={busy} aria-invalid={invalid("kind")} aria-describedby={described("kind", false)} onChange={(event) => set({ kind: event.target.value as Kind | "" })} data-testid="ai-help-kind">
              <NativeSelectOption value="">Choose a service</NativeSelectOption>
              {kindChoices.map((c) => <NativeSelectOption key={c.value} value={c.value}>{c.label}</NativeSelectOption>)}
            </NativeSelect>
            {error("kind")}
          </Field>
          {values.kind === "other" && <Field data-invalid={invalid("address")}>
            <FieldLabel htmlFor={`${ids}-address`}>Address</FieldLabel>
            <Input id={`${ids}-address`} type="url" inputMode="url" autoComplete="off" spellCheck={false} dir="ltr" value={values.address} disabled={busy} aria-invalid={invalid("address")} aria-describedby={described("address", true)} onChange={(event) => set({ address: event.target.value })} data-testid="ai-help-address" />
            <FieldDescription id={`${ids}-address-hint`}>One that speaks the OpenAI chat format. https://, or http:// for one on this server, such as http://127.0.0.1:11434.</FieldDescription>
            {error("address")}
          </Field>}
          {values.kind && <Field data-invalid={invalid("key")}>
            <FieldLabel htmlFor={`${ids}-key`}>{values.kind === "other" ? "Key (if the service asks for one)" : "Key"}</FieldLabel>
            <Input id={`${ids}-key`} type="password" autoComplete="off" spellCheck={false} dir="ltr" value={values.key} disabled={busy} aria-invalid={invalid("key")} aria-describedby={described("key", true)} onChange={(event) => set({ key: event.target.value })} data-testid="ai-help-key" />
            <FieldDescription id={`${ids}-key-hint`}>{kept ? "A key is saved. Leave this empty to keep it." : "It is saved on this server and never shown again."}</FieldDescription>
            {error("key")}
          </Field>}
          {values.kind && <Field data-invalid={invalid("model")}>
            <FieldLabel htmlFor={`${ids}-model`}>Model</FieldLabel>
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <NativeSelect id={`${ids}-model`} value={values.model} disabled={busy || offered.length === 0} dir="ltr" aria-invalid={invalid("model")} aria-describedby={described("model", true)} onChange={(event) => { setValues({ ...values, model: event.target.value }); setWrong({}); }} data-testid="ai-help-model">
                <NativeSelectOption value="">{offered.length ? "Pick a model" : "No list yet"}</NativeSelectOption>
                {offered.map((m) => <NativeSelectOption key={m} value={m}>{m}</NativeSelectOption>)}
              </NativeSelect>
              <Button type="button" variant="outline" disabled={busy} focusableWhenDisabled onClick={load} data-testid="ai-help-load">{change.busy === "models" ? spinner : null}{change.busy === "models" ? "Loading…" : "Load models"}</Button>
            </div>
            <FieldDescription id={`${ids}-model-hint`}>Load models asks the service for its list. Nothing about your websites is sent.</FieldDescription>
            {error("model")}
          </Field>}
        </FieldGroup>
          {failure("models")}
          {failure("save")}
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" disabled={busy} focusableWhenDisabled data-testid="ai-help-save">{change.busy === "save" ? spinner : null}{change.busy === "save" ? "Saving…" : saved.on ? "Save" : "Turn on AI help"}</Button>
            <Button type="button" variant="outline" disabled={busy} onClick={cancel} data-testid="cancel-ai-help">Cancel</Button>
          </div>
        </form>}
        {failure("off")}
        <SavedLine testId="ai-help-status" text={change.said("models") || change.said("save") || change.said("off")} saved={!change.said("models")} />
        <Disclosure label="What is sent, and when">
          <p>You see the exact text before anything goes: it is sent when you press Send, and a change the model suggests is made when you press Change it. The one exception is a website where an admin turned on “{automaticTitle}” in its Settings: there, lines are sent and limits raised without a press.</p>
        </Disclosure>
      </>}>
        {saved.on && !confirming && <Button type="button" variant="ghost" disabled={busy} onClick={() => setConfirming(true)} data-testid="ai-help-off">Turn off</Button>}
        {!open && <Button ref={focus.button} type="button" variant="outline" disabled={busy} onClick={begin} data-testid="change-ai-help">{saved.on ? "Change" : "Turn on"}<span className="sr-only"> AI help</span></Button>}
      </SettingRow>
    </SettingRows>}
  </section>;
}
