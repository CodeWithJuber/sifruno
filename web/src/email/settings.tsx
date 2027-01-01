import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { checkReply, checkSpam, dayWords, getMailboxSettings, maxSenders, replyDraft, replyEnded, senderList } from "@/lib/mailbox-settings";
import type { AutomaticReply, MailboxSettings, ReplyProblems, SpamFolder, SpamSettings } from "@/lib/mailbox-settings";
import { isBranded } from "@/lib/product";
import { address, whatFailed } from "@/lib/website-email-api";
import type { Mailbox, WebsiteEmail } from "@/lib/website-email-api";
import { useRead } from "@/websites/state";
import { Shell } from "./dialogs";

// What one mailbox does by itself, from its row's menu: the automatic reply,
// and what happens to spam. Each dialog reads the mail server when it opens,
// and sends its change for what it then showed.

interface Common { email: WebsiteEmail; mailbox: Mailbox; busy: boolean; problem?: Problem; onClose: () => void }

// A server whose mail server was set up before these settings. host: the
// host's name for a customer, undefined for the host itself.
export function SettingsOff({ host }: { host?: string }) {
  return <div className="flex min-w-0 flex-col gap-1 text-sm text-muted-foreground" data-testid="settings-off">
    <p>This server's mail server has no automatic replies and spam settings yet. Everything else here works as before. {host ? `Ask ${host} to update ${isBranded() ? "this panel" : "Sifruno"}.` : "Run the installer again on the server to add them."}</p>
    {!host && <Disclosure label="Technical details">
      <p className="wrap-anywhere">Run install.sh as root with the options it was installed with, --email and --mail-host NAME among them; /etc/sifruno/install-options lists them. It makes a second key for the mail server, which can set these two things and read no mail, and stops the mail server for a moment.</p>
    </Disclosure>}
  </div>;
}

// The form of a dialog: what the mail server has, until something is typed.
// A change stands on the answer the person saw, also when it is read again.
function useSettingsForm<Draft extends object>(email: WebsiteEmail, mailbox: Mailbox, start: (settings: MailboxSettings) => Draft, first: (draft: Draft) => string) {
  const read = useRead<MailboxSettings>(undefined, (signal) => getMailboxSettings(email.account_id, mailbox.name, { signal }), whatFailed.settings);
  const [edited, setEdited] = useState<{ settings: MailboxSettings; draft: Draft }>();
  const form = edited ?? (read.data && { settings: read.data, draft: start(read.data) });
  const edit = (part: Partial<Draft>) => { if (form) setEdited({ settings: form.settings, draft: { ...form.draft, ...part } }); };
  // The form comes after the dialog took the focus: on to its first control.
  const control = form && first(form.draft), focused = useRef(false);
  useEffect(() => {
    if (!control || focused.current) return;
    focused.current = true;
    document.getElementById(control)?.focus();
  }, [control]);
  return { read, form, edit };
}

function SettingsDialog({ title, description, read, ready, busy, problem, onClose, onSubmit, testId, children }: {
  title: ReactNode; description: ReactNode; read: { problem?: Problem; retry: () => Promise<unknown> }; ready: boolean;
  busy: boolean; problem?: Problem; onClose: () => void; onSubmit: () => void; testId: string; children?: ReactNode;
}) {
  const failed = !ready && read.problem;
  return <Shell title={title} description={description} busy={busy} problem={problem} onClose={onClose} onSubmit={onSubmit}
    confirm={failed ? undefined : "Save"} busyLabel="Saving…" cancel={failed ? "Close" : "Cancel"} disabled={!ready} testId={testId}>
    {ready ? children : failed ? <ProblemAlert problem={failed} onRetry={read.retry} testId={`${testId}-unread`} />
      : <div aria-busy="true" className="flex flex-col gap-3" data-testid={`${testId}-loading`}>
        <span role="status" className="sr-only">Reading the mail server…</span>
        <Skeleton className="h-5 w-48" /><Skeleton className="h-20 w-full" />
      </div>}
  </Shell>;
}

const focusOn = (id: string) => window.requestAnimationFrame(() => document.getElementById(id)?.focus());

export function ReplyDialog({ email, mailbox, busy, problem, onClose, onSave }: Common & { onSave: (shown: MailboxSettings, draft: AutomaticReply) => void }) {
  const { read, form, edit } = useSettingsForm(email, mailbox, replyDraft, () => "reply-on");
  const [errors, setErrors] = useState<ReplyProblems>({});
  const draft = form?.draft, settings = form?.settings, full = address(mailbox.name, email.domain);
  const change = (part: Partial<AutomaticReply>, error?: keyof ReplyProblems) => { edit(part); if (error) setErrors({ ...errors, [error]: undefined }); };
  const submit = () => {
    if (!form) return;
    if (!form.draft.on) {
      if (form.settings.reply.on) onSave(form.settings, form.draft); else onClose();
      return;
    }
    const wrong = checkReply(form.draft, form.settings.today);
    // A date begun and not finished is no date to the browser, and would be
    // sent as none.
    for (const [id, key] of [["reply-first", "first"], ["reply-last", "last"]] as const) {
      const field = document.getElementById(id);
      if (field instanceof HTMLInputElement && field.validity.badInput) wrong[key] = "Enter a whole date, or clear this field.";
    }
    setErrors(wrong);
    const bad = (["subject", "text", "first", "last"] as const).find((key) => wrong[key]);
    if (bad) focusOn(`reply-${bad}`); else onSave(form.settings, form.draft);
  };
  const day = (key: "first" | "last", label: string) => {
    const field = key === "first" ? "first_day" : "last_day";
    return <Field data-invalid={errors[key] ? true : undefined}>
      <FieldLabel htmlFor={`reply-${key}`}>{label}</FieldLabel>
      <Input id={`reply-${key}`} type="date" value={draft?.[field] ?? ""} max="2099-12-31" aria-describedby={errors[key] ? `reply-${key}-error` : "reply-days-hint"} aria-invalid={errors[key] ? true : undefined}
        onChange={(e) => change({ [field]: e.target.value }, key)} data-testid={`reply-${key}`} />
      {errors[key] && <FieldError id={`reply-${key}-error`} data-testid={`reply-${key}-error`}>{errors[key]}</FieldError>}
    </Field>;
  };
  return <SettingsDialog title={<>Automatic reply of <bdi translate="no">{full}</bdi></>}
    description="Whoever writes to this mailbox gets it once in 30 days, and again after you change it or the spam settings. Mail that a forwarder on this server passes here is answered too, from this mailbox's address. Mailing lists, other automatic replies and spam get none."
    read={read} ready={Boolean(form)} busy={busy} problem={problem} onClose={onClose} onSubmit={submit} testId="reply-dialog">
    {draft && settings && <>
      <Field orientation="horizontal">
        <Switch id="reply-on" checked={draft.on} disabled={busy} onCheckedChange={(on) => change({ on })} aria-describedby={replyEnded(settings) ? "reply-on-hint" : undefined} data-testid="reply-on" />
        <FieldContent>
          <FieldLabel htmlFor="reply-on">Reply automatically</FieldLabel>
          {replyEnded(settings) && <FieldDescription id="reply-on-hint" data-testid="reply-ended">The last reply ended on {dayWords(settings.reply.last_day)}.</FieldDescription>}
        </FieldContent>
      </Field>
      {draft.on && <>
        <Field data-invalid={errors.subject ? true : undefined}>
          <FieldLabel htmlFor="reply-subject">Subject</FieldLabel>
          <Input id="reply-subject" dir="auto" value={draft.subject} autoComplete="off" aria-describedby={errors.subject ? "reply-subject-error" : undefined} aria-invalid={errors.subject ? true : undefined}
            onChange={(e) => change({ subject: e.target.value }, "subject")} data-testid="reply-subject" />
          {errors.subject && <FieldError id="reply-subject-error" data-testid="reply-subject-error">{errors.subject}</FieldError>}
        </Field>
        <Field data-invalid={errors.text ? true : undefined}>
          <FieldLabel htmlFor="reply-text">Message</FieldLabel>
          <Textarea id="reply-text" dir="auto" rows={5} value={draft.text} className="max-h-64" aria-describedby={errors.text ? "reply-text-error" : undefined} aria-invalid={errors.text ? true : undefined}
            onChange={(e) => change({ text: e.target.value }, "text")} data-testid="reply-text" />
          {errors.text && <FieldError id="reply-text-error" data-testid="reply-text-error">{errors.text}</FieldError>}
        </Field>
        <div className="flex flex-col gap-2">
          <div className="grid gap-4 sm:grid-cols-2">{day("first", "First day (optional)")}{day("last", "Last day (optional)")}</div>
          <FieldDescription id="reply-days-hint" data-testid="reply-days-hint">Whole days in this server's time zone, <bdi translate="no">{settings.timezone}</bdi>. Today is {dayWords(settings.today)} there. Without a last day, it replies until you turn it off.</FieldDescription>
        </div>
      </>}
    </>}
  </SettingsDialog>;
}

interface SpamDraft { folder: SpamFolder; never: string; always: string }
const spamDraft = ({ spam }: MailboxSettings): SpamDraft => ({ folder: spam.folder, never: spam.never.join("\n"), always: spam.always.join("\n") });
const folders = [
  { value: "junk", label: "Put it in the Junk folder", hint: "Look there now and then: real mail can land in it." },
  { value: "inbox", label: "Leave it in the inbox", hint: "It is not sorted out, so spam stands between other mail." },
] as const;

export function SpamDialog({ email, mailbox, busy, problem, onClose, onSave }: Common & { onSave: (shown: MailboxSettings, spam: SpamSettings) => void }) {
  const { read, form, edit } = useSettingsForm(email, mailbox, spamDraft, (draft) => `spam-${draft.folder}`);
  const [errors, setErrors] = useState<{ never?: string; always?: string }>({});
  const draft = form?.draft, others = form?.settings.others ?? 0, full = address(mailbox.name, email.domain);
  const submit = () => {
    if (!form) return;
    const never = senderList(form.draft.never), always = senderList(form.draft.always), wrong = checkSpam(never, always);
    setErrors(wrong);
    if (wrong.never || wrong.always) focusOn(wrong.never ? "spam-never" : "spam-always");
    else onSave(form.settings, { folder: form.draft.folder, never, always });
  };
  const list = (key: "never" | "always", label: string, hint: string) => <Field data-invalid={errors[key] ? true : undefined}>
    <FieldLabel htmlFor={`spam-${key}`}>{label}</FieldLabel>
    <Textarea id={`spam-${key}`} dir="ltr" rows={2} value={draft?.[key] ?? ""} autoComplete="off" spellCheck={false} autoCapitalize="none" inputMode="email" className="max-h-48" aria-describedby={`spam-${key}-hint${errors[key] ? ` spam-${key}-error` : ""}`} aria-invalid={errors[key] ? true : undefined}
      onChange={(e) => { edit({ [key]: e.target.value }); setErrors({ ...errors, [key]: undefined }); }} data-testid={`spam-${key}`} />
    <FieldDescription id={`spam-${key}-hint`}>{hint}</FieldDescription>
    {errors[key] && <FieldError id={`spam-${key}-error`} className="wrap-anywhere" data-testid={`spam-${key}-error`}>{errors[key]}</FieldError>}
  </Field>;
  return <SettingsDialog title={<>Spam settings of <bdi translate="no">{full}</bdi></>}
    description="The mail server checks every message. Choose what happens to one that looks like spam."
    read={read} ready={Boolean(form)} busy={busy} problem={problem} onClose={onClose} onSubmit={submit} testId="spam-dialog">
    {draft && <>
      <FieldSet>
        <FieldLegend variant="label" id="spam-folder-legend">Mail that looks like spam</FieldLegend>
        <RadioGroup aria-labelledby="spam-folder-legend" value={draft.folder} disabled={busy} onValueChange={(value: unknown) => edit({ folder: value === "inbox" ? "inbox" : "junk" })}>
          {folders.map(({ value, label, hint }) => <Field key={value} orientation="horizontal">
            <RadioGroupItem value={value} id={`spam-${value}`} aria-describedby={`spam-${value}-hint`} data-testid={`spam-${value}`} />
            <FieldContent>
              <FieldLabel htmlFor={`spam-${value}`} className="font-normal">{label}</FieldLabel>
              <FieldDescription id={`spam-${value}-hint`}>{hint}</FieldDescription>
            </FieldContent>
          </Field>)}
        </RadioGroup>
      </FieldSet>
      {list("never", "Never spam", `Whole addresses, or @example.com for everyone there, one on each line, at most ${maxSenders}. It works for mail that is proven to come from that domain.`)}
      {list("always", "Always spam", "Written the same way. Their mail goes to the Junk folder, even when other spam stays in the inbox. An address counts before a domain: name@example.com here wins over @example.com above.")}
      {others > 0 && <p className="text-sm text-muted-foreground" data-testid="spam-others">{others === 1 ? "One more rule or sender of this mailbox was" : `${others} more rules or senders of this mailbox were`} not made in this panel. {others === 1 ? "It stays as it is." : "They stay as they are."}</p>}
    </>}
  </SettingsDialog>;
}
