import { useId } from "react";
import { ExternalLink } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field";
import { StatusLight } from "@/components/ui/status-light";
import { Switch } from "@/components/ui/switch";
import { formatDateTime } from "@/lib/format";
import { noPreviews, previewLeftOut, previewProblem, previewsEnded, previewsHint, previewsPrivate, previewStateWords, previewsUnknown, previewsWaiting } from "@/lib/git-previews";
import type { GitPreview, GitPreviews as Previews } from "@/lib/git-previews";
import { t } from "@/lib/i18n";
import { serverWordsForCustomer } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { CopyFact } from "./CopyFact";
import { useHostName } from "./state";

// Previews of pull requests, under a website's Deploy from Git. An admin has
// the switch; a customer sees the previews there are, and nothing when there
// are none to have. locked is for the time of a change, as in Automatic.
export function GitPreviews({ previews, suspended, saving, may, locked, problem, onChange }: { previews: Previews; suspended: boolean; saving: boolean; may: boolean; locked: boolean; problem?: Problem; onChange: (on: boolean) => void }) {
  const ids = useId();
  const { viewer } = useShell();
  const hostName = useHostName();
  const words = (text: string) => viewer.restricted ? serverWordsForCustomer(text, hostName) : text;
  const { on, list } = previews;
  if (!on && list.length === 0 && viewer.restricted) return null;
  const unknown = previewsUnknown(previews);
  const ended = previewsEnded(previews);
  const canSwitch = !viewer.restricted && (previews.available || on);
  return <section className="flex min-w-0 flex-col gap-3 border-t border-border pt-3" aria-labelledby={`${ids}-name`} data-testid="git-previews" data-on={String(on)}>
    {canSwitch
      ? <Field orientation="horizontal" data-disabled={may ? undefined : true} className="gap-3">
        <FieldContent>
          <FieldLabel id={`${ids}-name`} htmlFor={`${ids}-switch`}>{t("Previews of pull requests")}</FieldLabel>
          <FieldDescription id={`${ids}-hint`} data-testid="git-previews-hint">{previewsHint(previews, suspended)}</FieldDescription>
        </FieldContent>
        <Switch id={`${ids}-switch`} checked={saving ? !on : on} disabled={!may} readOnly={locked} aria-busy={saving} aria-describedby={`${ids}-hint`} onCheckedChange={(next) => { if (!locked) onChange(next); }} data-testid="git-previews-switch" />
      </Field>
      : <div className="flex flex-col gap-1">
        <h3 id={`${ids}-name`} className="text-sm font-medium">{t("Previews of pull requests")}</h3>
        <p className="text-sm text-muted-foreground" data-testid="git-previews-hint">{previews.available || on ? previewsHint(previews, suspended, false) : previews.unavailable}</p>
      </div>}
    {problem && <ProblemAlert problem={problem} testId="git-previews-change-problem" />}
    {unknown && <ProblemAlert problem={unknown} testId="git-previews-unknown" />}
    {previews.problem && <ProblemAlert testId="git-previews-problem" problem={{
      what: t("The panel could not look for pull requests"), why: `${words(previews.problem.detail)} ${t("The panel goes on trying by itself.")}`, next: "",
      technical: [`${t("Since")} ${formatDateTime(previews.problem.since)}`, previews.problem.technical].filter(Boolean).join("\n"), status: 0,
    }} />}
    {on && list.length > 0 && <div className="flex flex-col gap-1" data-testid="git-previews-sign-in">
      <p className="text-sm text-muted-foreground">{t("Every preview asks for this user name and password. Search engines do not get in.")}</p>
      {previews.private && <p className="text-sm text-muted-foreground" data-testid="git-previews-private">{previewsPrivate()}</p>}
      <dl className="flex flex-col gap-1">
        <CopyFact label={t("User name")} value={previews.user} testId="git-previews-user" />
        <CopyFact label={t("Password")} value={previews.password} testId="git-previews-password" />
      </dl>
    </div>}
    {list.length > 0 && <ul className="flex flex-col divide-y divide-border border-y border-border" aria-labelledby={`${ids}-name`} data-testid="git-previews-list">
      {list.map((one) => <PreviewRow key={one.number + one.branch} preview={one} inside={previews.private} words={words} />)}
    </ul>}
    {on && !suspended && list.length === 0 && previews.checked !== "" && !previews.problem && previews.waiting.length === 0 && ended.length === 0 && <p className="text-sm text-muted-foreground" data-testid="git-previews-none">{noPreviews()}</p>}
    {on && previews.waiting.length > 0 && <p className="text-sm text-foreground wrap-anywhere" data-testid="git-previews-waiting">{previewsWaiting(previews)}</p>}
    {on && ended.map((sentence) => <p key={sentence} className="text-sm text-muted-foreground wrap-anywhere" data-testid="git-previews-ended">{sentence}</p>)}
  </section>;
}

function PreviewRow({ preview, inside, words }: { preview: GitPreview; inside: boolean; words: (text: string) => string }) {
  const state = previewStateWords(preview);
  const leftOut = previewLeftOut(preview);
  // Its address answers once it has files, and not while it is suspended or
  // on its way out.
  const opens = preview.live !== "" && (preview.state === "ready" || preview.state === "updating" || preview.state === "failed");
  const host = preview.url.replace(/^https?:\/\//, "").replace(/\/$/, "");
  const problem = preview.problem && previewProblem({ ...preview, problem: preview.problem }, words(preview.problem.detail));
  const commits = [`${t("Newest commit")}: ${preview.commit}`, `${t("Commit in the preview")}: ${preview.live || "-"}`].join("\n");
  return <li className="flex min-w-0 flex-col gap-1 py-3 text-sm" data-testid="git-preview" data-number={preview.number} data-state={preview.state}>
    <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
      <p className="min-w-0 wrap-anywhere text-foreground"><span className="font-medium">{t("Pull request {number}", { number: preview.number })}</span> <code className="font-mono text-xs text-muted-foreground" dir="ltr" translate="no" data-testid="git-preview-branch">{preview.branch}</code></p>
      <StatusLight tone={state.tone} label={state.label} />
    </div>
    {opens
      ? <a href={preview.url} target="_blank" rel="noopener noreferrer" className="flex w-fit max-w-full items-start gap-1 underline underline-offset-4 pointer-coarse:min-h-11 pointer-coarse:items-center" data-testid="git-preview-link">
        <bdi className="min-w-0 wrap-anywhere" translate="no">{host}</bdi><ExternalLink className="mt-0.5 size-4 shrink-0 pointer-coarse:mt-0" aria-hidden="true" /><span className="sr-only">{t("(opens in a new tab)")}</span>
      </a>
      : <p className="wrap-anywhere text-muted-foreground"><bdi translate="no">{host}</bdi></p>}
    {preview.live && <p className="wrap-anywhere text-muted-foreground">
      {preview.subject && <><bdi translate="no" data-testid="git-preview-subject">{preview.subject}</bdi> · </>}{t("updated {when}", { when: formatDateTime(preview.updated) })}
    </p>}
    {opens && !preview.secure && !inside && <p className="text-muted-foreground" data-testid="git-preview-plain">{t("It has no certificate yet, so its address starts with http:// and the password is not protected on the way. The panel asks for one again every hour.")}</p>}
    {leftOut && <p className="text-muted-foreground" data-testid="git-preview-left-out">{leftOut}</p>}
    {problem
      ? <div className="mt-1"><ProblemAlert problem={{ ...problem, technical: `${problem.technical}\n${commits}` }} testId="git-preview-problem" /></div>
      : <Disclosure label={t("Technical details")} technical>{commits}</Disclosure>}
  </li>;
}
