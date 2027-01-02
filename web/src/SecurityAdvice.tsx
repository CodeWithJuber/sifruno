import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { RefreshCw } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { RetryButton } from "@/components/retry-button";
import { SectionHeader } from "@/components/section-header";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import type { StatusTone } from "@/components/ui/status-light";
import { Textarea } from "@/components/ui/textarea";
import { useLanguage } from "@/hooks/use-language";
import { formatDateTime } from "@/lib/format";
import { t, tn, tx } from "@/lib/i18n";
import { adviceRoutes, bringCheckBack, checkAction, checkFound, checkTitle, checkWhy, dismissCheck, getSecurityAdvice, groups, otherWebsites, reasonProblem, scoreWords, SecurityAdviceError, stateWords, unknownWords, websitePlace, whatFailed } from "@/lib/security-advice";
import type { Advice, Check, CheckId, CheckState } from "@/lib/security-advice";
import { useShell } from "@/shell/context";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { BusyButton } from "@/websites/busy-button";
import { useChange, useRead } from "@/websites/state";

// "How safe is this server", the first card on the Security page, for an
// admin: a score, what needs work with the one screen that puts each right,
// what nobody can tell yet, and folded below, the good checks and those an
// admin set aside. The words, the order and the requests are
// lib/security-advice.ts.

const card = "flex min-w-0 scroll-mt-20 flex-col gap-4 rounded-lg border border-border bg-card p-4 md:p-6";
const tones: Record<CheckState, StatusTone> = { good: "success", bad: "warning", unknown: "neutral" };
const heading = "security-advice-heading";

type Action = `${"dismiss" | "bringBack"}:${CheckId}`;

function CheckWords({ check }: { check: Check }) {
  const others = otherWebsites(check);
  return <div className="flex min-w-0 flex-1 basis-72 flex-col gap-1">
    <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
      <h3 className="text-sm font-medium wrap-anywhere">{checkTitle(check.id)}</h3>
      <StatusLight tone={tones[check.state]} label={t(stateWords[check.state])} />
    </div>
    <p className="max-w-prose text-sm text-foreground wrap-anywhere" data-testid="advice-found">{checkFound(check)}</p>
    {check.state !== "good" && <p className="max-w-prose text-sm text-muted-foreground">{checkWhy(check.id)}</p>}
    {check.state !== "good" && (others.named.length > 0 || others.more > 0) && <p className="text-sm text-muted-foreground wrap-anywhere" data-testid="advice-others">
      {t("Also:")} {others.named.map((site, index) => <span key={site.account_id} className="bidi-page">{index > 0 && ", "}<Link {...websitePlace(check.id, site.account_id)} className="text-foreground underline underline-offset-4 hover:text-primary"><bdi translate="no">{site.domain}</bdi></Link></span>)}
      {others.more > 0 && <> {tn(others.more, "and 1 more", "and {n} more")}</>}
    </p>}
    {check.technical && <Disclosure label={t("Technical details")} technical>{check.technical}</Disclosure>}
  </div>;
}

// The first thing to do is the one filled button.
function OpenLink({ check, first }: { check: Check; first: boolean }) {
  const { label, ...place } = checkAction(check);
  return <Link {...place} className={buttonVariants({ variant: first ? "default" : "outline", size: "sm", className: "h-auto min-h-8 max-w-full whitespace-normal wrap-anywhere pointer-coarse:min-h-11" })} data-testid="advice-open">{label}</Link>;
}

interface RowProps { check: Check; change: ReturnType<typeof useChange<Action>>; locked: boolean; stale: boolean; onReload: () => void; loading: boolean }

function Failure({ problem, stale, loading, onReload }: { problem: ReturnType<RowProps["change"]["failed"]>; stale: boolean; loading: boolean; onReload: () => void }) {
  if (!problem) return null;
  return <ProblemAlert problem={problem} testId="advice-change-problem">
    {stale && <Button type="button" variant="outline" size="sm" disabled={loading} onClick={onReload} data-testid="advice-reload"><RefreshCw aria-hidden="true" />{t("Load the checks again")}</Button>}
  </ProblemAlert>;
}

// A check that is not good: its screen, and setting it aside with a reason.
function OpenCheck({ check, first, change, locked, stale, loading, onReload, onDismiss }: RowProps & { first: boolean; onDismiss: (check: Check, reason: string) => Promise<boolean> }) {
  const ids = useId();
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState("");
  const [checked, setChecked] = useState(false);
  const field = useRef<HTMLTextAreaElement>(null);
  const focus = useRowForm(open);
  const name: Action = `dismiss:${check.id}`;
  const wrong = checked ? reasonProblem(reason) : "";
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (change.busy) return;
    setChecked(true);
    if (reasonProblem(reason)) { field.current?.focus(); return; }
    void onDismiss(check, reason);
  };
  const cancel = () => { change.reset(); setOpen(false); setChecked(false); };
  return <li className="flex min-w-0 flex-col gap-3 py-4 first:pt-0 last:pb-0" data-testid="advice-check" data-check={check.id} data-state={check.state} data-code={check.code}>
    <div className="flex min-w-0 flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <CheckWords check={check} />
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <OpenLink check={check} first={first} />
        {!open && !locked && <Button ref={focus.button} type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" disabled={Boolean(change.busy)} aria-label={t("Set aside: {check}", { check: checkTitle(check.id) })}
          onClick={() => { change.reset(); setOpen(true); }} data-testid="advice-dismiss">{t("Set aside")}</Button>}
      </div>
    </div>
    {open && <form ref={focus.form} className="flex min-w-0 flex-col gap-3" noValidate onSubmit={submit} data-testid="advice-dismiss-form">
      <Field data-invalid={wrong ? true : undefined}>
        <FieldLabel htmlFor={`${ids}-reason`}>{t("Why is this fine on your server?")}</FieldLabel>
        <Textarea ref={field} id={`${ids}-reason`} dir="auto" rows={2} className="max-h-40 max-w-prose" value={reason} readOnly={Boolean(change.busy)} onChange={(event) => setReason(event.target.value)}
          aria-invalid={wrong ? true : undefined} aria-describedby={`${ids}-hint${wrong ? ` ${ids}-error` : ""}`} data-testid="advice-reason" />
        <FieldDescription id={`${ids}-hint`}>{t("Every admin can read the reason. The check then no longer counts, until you bring it back.")}</FieldDescription>
        {wrong && <FieldError id={`${ids}-error`} data-testid="advice-reason-error">{wrong}</FieldError>}
      </Field>
      <div className="flex flex-wrap gap-2">
        <BusyButton type="submit" size="sm" className="pointer-coarse:min-h-11" busy={change.busy === name} busyLabel={t("Saving…")} disabled={Boolean(change.busy)} data-testid="advice-dismiss-save">{t("Set aside")}</BusyButton>
        <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" disabled={Boolean(change.busy)} onClick={cancel}>{t("Cancel")}</Button>
      </div>
    </form>}
    <Failure problem={change.failed(name)} stale={stale} loading={loading} onReload={onReload} />
  </li>;
}

function AsideCheck({ check, change, locked, stale, loading, onReload, onBringBack }: RowProps & { onBringBack: (check: Check) => void }) {
  const name: Action = `bringBack:${check.id}`;
  const { reason, at, by } = check.aside!;
  const when = formatDateTime(at, "date");
  return <li className="flex min-w-0 flex-col gap-3 py-4 last:pb-0" data-testid="advice-aside" data-check={check.id} data-state={check.state}>
    <div className="flex min-w-0 flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <div className="flex min-w-0 flex-1 basis-72 flex-col gap-2">
        <div className="flex min-w-0"><CheckWords check={check} /></div>
        <div className="flex max-w-prose min-w-0 flex-col gap-1 border-s-2 border-border ps-3 text-sm">
          <p dir="auto" className="text-foreground wrap-anywhere" data-testid="advice-aside-reason">{reason}</p>
          <p className="text-xs text-muted-foreground wrap-anywhere">{by
            ? tx("Set aside by {name} on {when}", { name: <bdi key="name" translate="no">{by}</bdi>, when })
            : t("Set aside with the access key on {when}", { when })}</p>
        </div>
      </div>
      {!locked && <BusyButton type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" busy={change.busy === name} busyLabel={t("Saving…")} disabled={Boolean(change.busy)} onClick={() => onBringBack(check)}
        aria-label={change.busy === name ? undefined : t("Bring back: {check}", { check: checkTitle(check.id) })} data-testid="advice-bring-back">{t("Bring back")}</BusyButton>}
    </div>
    <Failure problem={change.failed(name)} stale={stale} loading={loading} onReload={onReload} />
  </li>;
}

export function SecurityAdvice() {
  const { viewer } = useShell();
  if (!viewer.can(adviceRoutes.read) || viewer.restricted) return null;
  return <SecurityAdviceCard canChange={viewer.can(adviceRoutes.dismiss) && viewer.can(adviceRoutes.bringBack)} csrf={viewer.session?.csrf_token ?? ""} />;
}

function SecurityAdviceCard({ canChange, csrf }: { canChange: boolean; csrf: string }) {
  useLanguage();
  const { data, problem, loading, retry, replace } = useRead<Advice>(undefined, (signal) => getSecurityAdvice({ signal }), whatFailed.read);
  const change = useChange<Action>();
  const [stale, setStale] = useState(false);
  // The row that was changed moves to another list, and its button goes with
  // it: the keyboard goes on from the card's heading.
  const moved = useRef(false);
  useEffect(() => {
    if (change.busy || !moved.current) return;
    moved.current = false;
    const active = document.activeElement;
    if (!active || active === document.body || active.id === "panel-main") document.getElementById(heading)?.focus({ preventScroll: true });
  });
  const run = (action: "dismiss" | "bringBack", check: Check, work: () => Promise<Advice>, done: string) => {
    setStale(false);
    return change.run(`${action}:${check.id}`, whatFailed[action], () => work().catch((error: unknown) => {
      if (error instanceof SecurityAdviceError) setStale(error.stale);
      throw error;
    }), (next) => { replace(next); moved.current = true; return done; });
  };
  const reload = () => { change.reset(); setStale(false); void retry(); };
  const lists = data && groups(data);
  const row = { change, stale, loading, onReload: reload, locked: !canChange || Boolean(data?.aside_problem) };
  return <section id="security-advice" aria-labelledby={heading} className={card} aria-busy={loading} data-testid="security-advice">
    <SectionHeader id={heading} tabIndex={-1} title={t("How safe is this server")} actions={data && !problem && <RetryButton onRetry={retry} retrying={loading} data-testid="advice-again">{t("Check again")}</RetryButton>}>
      {t("What the panel can see from here. It is a list to work through, not a promise that nobody can get in.")}
    </SectionHeader>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="advice-problem" />}
    {!data && !problem && <div role="status" aria-label={t("Checking the server…")} className="flex flex-col gap-3"><Skeleton className="h-8 w-64 max-w-full" /><Skeleton className="h-24 w-full" /></div>}
    {data && lists && <>
      <div className="flex flex-col gap-1" data-testid="advice-score" data-good={data.good} data-counted={data.counted} data-unknown={data.unknown}>
        <p className="text-xl font-semibold text-foreground tabular-nums wrap-anywhere">{scoreWords(data)}</p>
        <p className="text-sm text-muted-foreground wrap-anywhere">{[lists.work.length === 0 && data.counted > 0 ? t("Nothing needs work.") : "", unknownWords(data.unknown), t("Checked {when}.", { when: formatDateTime(data.checked_at, "auto") })].filter(Boolean).join(" ")}</p>
      </div>
      {data.aside_problem && <Alert variant="warning" data-testid="advice-aside-problem">
        <AlertTitle>{t("The checks set aside could not be read, so every check counts.")}</AlertTitle>
        <AlertDescription className="flex min-w-0 flex-col gap-2"><div>{data.aside_problem}</div>{data.aside_detail && <Disclosure label={t("Technical details")} technical>{data.aside_detail}</Disclosure>}</AlertDescription>
      </Alert>}
      <SavedLine testId="advice-status" text={change.notice} />
      {lists.work.length + lists.unknown.length > 0 && <ul role="list" aria-label={t("Checks to look at")} className="flex flex-col divide-y divide-border border-t border-border pt-4" data-testid="advice-open-list">
        {[...lists.work, ...lists.unknown].map((check, index) => <OpenCheck key={check.id} check={check} first={index === 0 && check.state === "bad"} {...row}
          onDismiss={(c, reason) => run("dismiss", c, () => dismissCheck(c.id, reason, data.revision, csrf), t("Set aside: {check}. It no longer counts.", { check: checkTitle(c.id) }))} />)}
      </ul>}
      {lists.good.length > 0 && <Disclosure label={tn(lists.good.length, "1 good check", "{n} good checks")} bodyClassName="max-w-none ps-0 text-foreground" testId="advice-good">
        <ul role="list" className="flex flex-col divide-y divide-border">{lists.good.map((check) => <li key={check.id} className="flex py-3" data-testid="advice-good-check" data-check={check.id}><CheckWords check={check} /></li>)}</ul>
      </Disclosure>}
      {lists.aside.length > 0 && <Disclosure label={tn(lists.aside.length, "1 check set aside, not counted", "{n} checks set aside, not counted")} bodyClassName="max-w-none ps-0 text-foreground" testId="advice-aside-list">
        <ul role="list" className="flex flex-col divide-y divide-border">{lists.aside.map((check) => <AsideCheck key={check.id} check={check} {...row}
          onBringBack={(c) => void run("bringBack", c, () => bringCheckBack(c.id, data.revision, csrf), t("Brought back: {check}. It counts again.", { check: checkTitle(c.id) }))} />)}</ul>
      </Disclosure>}
    </>}
  </section>;
}
