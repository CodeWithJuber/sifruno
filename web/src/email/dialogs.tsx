import { useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { address, checkMailboxName, checkPassword, checkSize, givenMb, mailboxName, maxAllowanceMb, sizeFields, startingMb } from "@/lib/website-email-api";
import type { Mailbox, SizeUnit, WebsiteEmail } from "@/lib/website-email-api";
import { BusyButton } from "@/websites/busy-button";
import { PasswordField, SizeField, sizeOf } from "./parts";

// The Email page's dialogs. Each is mounted only while it is open, so what
// was typed, a password too, is gone when it closes.

interface Common { email: WebsiteEmail; busy: boolean; problem?: Problem; onClose: () => void }

function Shell({ title, description, busy, problem, onClose, onSubmit, confirm, busyLabel, cancel = "Cancel", danger, disabled, testId, children }: {
  title: ReactNode; description: ReactNode; busy: boolean; problem?: Problem; onClose: () => void; onSubmit: () => void;
  confirm: string; busyLabel: string; cancel?: string; danger?: boolean; disabled?: boolean; testId: string; children?: ReactNode;
}) {
  const submit = (event: FormEvent<HTMLFormElement>) => { event.preventDefault(); if (!busy && !disabled) onSubmit(); };
  return <Dialog open onOpenChange={(next) => { if (!next && !busy) onClose(); }}>
    <DialogContent className="sm:max-w-md" showCloseButton={false} data-testid={testId}>
      <form method="post" className="contents" onSubmit={submit} noValidate>
        <DialogHeader>
          <DialogTitle className="wrap-anywhere leading-snug">{title}</DialogTitle>
          <DialogDescription className="wrap-anywhere">{description}</DialogDescription>
        </DialogHeader>
        {children}
        {problem && <ProblemAlert problem={problem} testId={`${testId}-problem`} />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy}>{cancel}</DialogClose>
          <BusyButton type="submit" variant={danger ? "destructive" : "default"} busy={busy} busyLabel={busyLabel} disabled={disabled} data-testid={`${testId}-confirm`}>{confirm}</BusyButton>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

export function NewMailboxDialog({ email, busy, problem, onClose, onSave }: Common & { onSave: (name: string, password: string, quotaMb: number) => void }) {
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const [size, setSize] = useState(() => sizeFields(startingMb(email)));
  const [errors, setErrors] = useState<{ name?: string; password?: string; size?: string }>({});
  const typed = mailboxName(name, email.domain);
  const left = Math.max(0, email.allowance_mb - givenMb(email.mailboxes));
  const submit = () => {
    const checked = checkSize(size.value, size.unit);
    const next = { name: checkMailboxName(name, email.domain, email.mailboxes), password: checkPassword(password), size: "problem" in checked ? checked.problem : undefined };
    setErrors(next);
    if (next.name || next.password || "problem" in checked) return;
    onSave(name, password, checked.mb);
  };
  return <Shell title="New mailbox" description={<>An address of <bdi translate="no">{email.domain}</bdi> with its own password.</>}
    busy={busy} problem={problem} onClose={onClose} onSubmit={submit} confirm="Make mailbox" busyLabel="Making…" testId="new-mailbox-dialog">
    <Field data-invalid={errors.name ? true : undefined}>
      <FieldLabel htmlFor="mailbox-name">Name, before the @</FieldLabel>
      <Input id="mailbox-name" dir="ltr" value={name} autoComplete="off" spellCheck={false} autoCapitalize="none" maxLength={320} aria-describedby="mailbox-address" aria-invalid={errors.name ? true : undefined}
        onChange={(e) => setName(e.target.value)} data-testid="mailbox-name" />
      <FieldDescription id="mailbox-address" className="wrap-anywhere">Address: <bdi translate="no">{address(typed || "name", email.domain)}</bdi></FieldDescription>
      {errors.name && <FieldError data-testid="mailbox-name-error">{errors.name}</FieldError>}
    </Field>
    <PasswordField value={password} onChange={setPassword} error={errors.password} />
    <SizeField id="mailbox-size" label="Size" value={size.value} unit={size.unit} onChange={(value, unit) => setSize({ value, unit })}
      hint={`${sizeOf(left)} of the website's ${sizeOf(email.allowance_mb)} is left.`} error={errors.size} />
  </Shell>;
}

export function PasswordDialog({ email, mailbox, busy, problem, onClose, onSave }: Common & { mailbox: Mailbox; onSave: (password: string) => void }) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string>();
  const submit = () => { const wrong = checkPassword(password); setError(wrong); if (!wrong) onSave(password); };
  return <Shell title={<>New password for <bdi translate="no">{address(mailbox.name, email.domain)}</bdi></>}
    description="The old password stops working at once, so every mail program that uses it needs the new one."
    busy={busy} problem={problem} onClose={onClose} onSubmit={submit} confirm="Set password" busyLabel="Setting…" testId="password-dialog">
    <PasswordField value={password} onChange={setPassword} error={error} />
  </Shell>;
}

export function SizeDialog({ email, mailbox, busy, problem, onClose, onSave }: Common & { mailbox: Mailbox; onSave: (quotaMb: number) => void }) {
  const [size, setSize] = useState(() => sizeFields(mailbox.quota_mb));
  const [error, setError] = useState<string>();
  const submit = () => {
    const checked = checkSize(size.value, size.unit);
    if ("problem" in checked) { setError(checked.problem); return; }
    setError(undefined); onSave(checked.mb);
  };
  return <Shell title={<>Size of <bdi translate="no">{address(mailbox.name, email.domain)}</bdi></>}
    description={`It holds ${sizeOf(mailbox.used_bytes / (1024 * 1024))} now. A size below that is allowed: new mail then waits, for up to three days, until there is room, and after that its sender gets a notice.`}
    busy={busy} problem={problem} onClose={onClose} onSubmit={submit} confirm="Change size" busyLabel="Changing…" testId="size-dialog">
    <SizeField id="mailbox-size" label="Size" value={size.value} unit={size.unit} onChange={(value, unit) => setSize({ value, unit })} error={error} />
  </Shell>;
}

export function DeleteMailboxDialog({ email, mailbox, busy, problem, onClose, onDelete }: Common & { mailbox: Mailbox; onDelete: () => void }) {
  const full = address(mailbox.name, email.domain);
  return <Shell title={<>Delete <bdi translate="no">{full}</bdi>?</>}
    description={<>Every message in <bdi translate="no">{full}</bdi> is deleted with it. The mail is gone for good: no backup of this website holds it. New mail to the address is refused.</>}
    busy={busy} problem={problem} onClose={onClose} onSubmit={onDelete} confirm="Delete mailbox" busyLabel="Deleting…" cancel="Keep it" danger testId="delete-mailbox-dialog" />;
}

// Turning email on, or changing what the mailboxes may add up to.
export function AllowanceDialog({ email, busy, problem, onClose, onSave }: Common & { onSave: (allowanceMb: number) => void }) {
  const [size, setSize] = useState<{ value: string; unit: SizeUnit }>(() => sizeFields(email.hosted ? email.allowance_mb : 5 * 1024));
  const [error, setError] = useState<string>();
  const submit = () => {
    const checked = checkSize(size.value, size.unit, maxAllowanceMb);
    if ("problem" in checked) { setError(checked.problem); return; }
    setError(undefined); onSave(checked.mb);
  };
  return <Shell
    title={email.hosted ? "Change the allowance" : <>Turn on email for <bdi translate="no">{email.domain}</bdi></>}
    description={email.hosted
      ? "The mailboxes' sizes together may not be more than this."
      : "This server then takes mail for the domain. Mail sent from this server to the domain arrives here at once; mail from elsewhere arrives once the domain's MX record points here."}
    busy={busy} problem={problem} onClose={onClose} onSubmit={submit} confirm={email.hosted ? "Change allowance" : "Turn on email"} busyLabel={email.hosted ? "Changing…" : "Turning on…"} testId="allowance-dialog">
    <SizeField id="allowance-size" label="Allowance" value={size.value} unit={size.unit} onChange={(value, unit) => setSize({ value, unit })}
      hint="What all this website's mailboxes may add up to." error={error} />
  </Shell>;
}

export function DisableDialog({ email, busy, problem, onClose, onDisable }: Common & { onDisable: (domain: string) => void }) {
  const [typed, setTyped] = useState("");
  const count = email.mailboxes.length;
  return <Shell title={<>Turn off email for <bdi translate="no">{email.domain}</bdi>?</>}
    description={`Every mailbox and every message is deleted${count ? ` (${count} ${count === 1 ? "mailbox" : "mailboxes"})` : ""}, and this cannot be undone. If the domain's MX record still points here, move it first: new mail is refused.`}
    busy={busy} problem={problem} onClose={onClose} onSubmit={() => onDisable(typed)} confirm="Delete all mail and turn off" busyLabel="Turning off…" cancel="Keep email on" danger disabled={typed !== email.domain} testId="disable-email-dialog">
    <Field>
      <FieldLabel htmlFor="disable-domain">Type <bdi translate="no" className="wrap-anywhere">{email.domain}</bdi> to confirm</FieldLabel>
      <Input id="disable-domain" dir="ltr" value={typed} autoComplete="off" spellCheck={false} autoCapitalize="none" onChange={(e) => setTyped(e.target.value)} data-testid="disable-domain" />
    </Field>
  </Shell>;
}
