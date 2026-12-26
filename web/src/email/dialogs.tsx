import { useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Textarea } from "@/components/ui/textarea";
import { address, checkForwardTo, checkMailboxName, checkPassword, checkSize, elsewhere, forwardAddresses, givenMb, goesToo, localName, mailboxName, maxAllowanceMb, maxForwardTo, sizeFields, startingMb } from "@/lib/website-email-api";
import type { Forwarder, Mailbox, SizeUnit, WebsiteEmail } from "@/lib/website-email-api";
import { BusyButton } from "@/websites/busy-button";
import { MissingAddresses, Websites } from "./forwarders";
import { PasswordField, SizeField, sizeOf } from "./parts";

// The Email page's dialogs. Each is mounted only while it is open, so what
// was typed, a password too, is gone when it closes.

interface Common { email: WebsiteEmail; busy: boolean; problem?: Problem; onClose: () => void }

export function Shell({ title, description, busy, problem, onClose, onSubmit, confirm, busyLabel, cancel = "Cancel", danger, disabled, testId, children }: {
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
    const next = { name: checkMailboxName(name, email.domain, email.mailboxes, email.forwarders), password: checkPassword(password), size: "problem" in checked ? checked.problem : undefined };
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
    description={`It holds ${sizeOf(mailbox.used_bytes / (1024 * 1024))} now. A size below that is allowed: new mail then waits, for up to three days, until there is room. After that its sender gets a notice, but nobody does for mail that came through a forwarder.`}
    busy={busy} problem={problem} onClose={onClose} onSubmit={submit} confirm="Change size" busyLabel="Changing…" testId="size-dialog">
    <SizeField id="mailbox-size" label="Size" value={size.value} unit={size.unit} onChange={(value, unit) => setSize({ value, unit })} error={error} />
  </Shell>;
}

// Where mail to a deleted address goes: the catch-all, unless that is the
// mailbox deleted.
const newMailTo = (email: WebsiteEmail, name: string) => email.catch_all && localName(email.catch_all, email.domain) !== name
  ? <>New mail to the address goes to <bdi translate="no">{email.catch_all}</bdi>, the catch-all.</> : "New mail to the address is refused.";

// What else changes when a mailbox is deleted.
function GoesTooList({ email, name }: { email: WebsiteEmail; name: string }) {
  const { catchAll, changed, deleted } = goesToo(email, name);
  if (!catchAll && !changed.length && !deleted.length) return null;
  const names = (list: string[]) => list.map((n) => <li key={n}><bdi translate="no" className="wrap-anywhere">{address(n, email.domain)}</bdi></li>);
  return <div className="flex flex-col gap-2 rounded-lg border border-border p-3 text-sm" data-testid="goes-too">
    <p className="font-medium">This changes too:</p>
    {catchAll && <p data-testid="goes-too-catch-all">The catch-all is turned off, because it goes to this address. Mail for addresses that do not exist is then refused.</p>}
    {changed.length > 0 && <div data-testid="goes-too-changed"><p>{changed.length === 1 ? "This forwarder stops" : "These forwarders stop"} passing mail to it and {changed.length === 1 ? "keeps its" : "keep their"} other addresses:</p><ul className="list-disc ps-5">{names(changed)}</ul></div>}
    {deleted.length > 0 && <div data-testid="goes-too-deleted"><p>{deleted.length === 1 ? "This forwarder is" : "These forwarders are"} deleted, with nowhere left to pass mail to:</p><ul className="list-disc ps-5">{names(deleted)}</ul></div>}
  </div>;
}

// Another website's forwarder leads to the mailbox: the mail server goes on
// taking that mail and drops it.
function NamedElsewhere({ mailbox }: { mailbox: Mailbox }) {
  const by = mailbox.named_by;
  if (!by) return null;
  const several = by.domains.length > 1;
  return <Alert variant="warning" data-testid="named-elsewhere">
    <AlertTitle>{several ? "Mail from other websites is lost too" : "Mail from another website is lost too"}</AlertTitle>
    <AlertDescription className="flex min-w-0 flex-col gap-2 text-foreground">
      <div>{by.domains.length === 0 ? "Another website on this server passes mail on to this mailbox."
        : <>{several ? "Websites on this server pass" : "A website on this server passes"} mail on to this mailbox: <Websites by={by} />.</>}</div>
      <div>That mail is lost once the mailbox is deleted, and nobody is told. The name cannot become a forwarder while that is so. {by.domains.length === 0
        ? "If you do not know about this, ask your host before you delete it." : `To avoid that, change the ${several ? "forwarders" : "forwarder"} there first.`}</div>
    </AlertDescription>
  </Alert>;
}

export function DeleteMailboxDialog({ email, mailbox, busy, problem, onClose, onDelete }: Common & { mailbox: Mailbox; onDelete: () => void }) {
  const full = address(mailbox.name, email.domain);
  return <Shell title={<>Delete <bdi translate="no">{full}</bdi>?</>}
    description={<>Every message in <bdi translate="no">{full}</bdi> is deleted with it. The mail is gone for good: no backup of this website holds it. {newMailTo(email, mailbox.name)}</>}
    busy={busy} problem={problem} onClose={onClose} onSubmit={onDelete} confirm="Delete mailbox" busyLabel="Deleting…" cancel="Keep it" danger testId="delete-mailbox-dialog">
    <div role="status"><NamedElsewhere mailbox={mailbox} /></div>
    <GoesTooList email={email} name={mailbox.name} />
  </Shell>;
}

// A new forwarder, or with forwarder the addresses of one that is there.
export function ForwarderDialog({ email, forwarder, busy, problem, onClose, onSave }: Common & { forwarder?: Forwarder; onSave: (name: string, to: string[]) => void }) {
  const [name, setName] = useState(forwarder?.name ?? "");
  const [typed, setTyped] = useState(forwarder?.to.join("\n") ?? "");
  const [errors, setErrors] = useState<{ name?: string; to?: string }>({});
  const local = mailboxName(name, email.domain), to = forwardAddresses(typed);
  const outside = elsewhere(to, email.domain).length > 0, keeps = to.some((a) => localName(a, email.domain));
  const submit = () => {
    const next = { name: forwarder ? undefined : checkMailboxName(name, email.domain, email.mailboxes, email.forwarders), to: checkForwardTo(to, local, email) };
    setErrors(next);
    if (!next.name && !next.to) onSave(local, to);
  };
  return <Shell title={forwarder ? <>Change <bdi translate="no">{address(forwarder.name, email.domain)}</bdi></> : "New forwarder"}
    description={forwarder ? "Choose where its mail goes from now on." : <>An address of <bdi translate="no">{email.domain}</bdi> without a mailbox, which passes its mail on.</>}
    busy={busy} problem={problem} onClose={onClose} onSubmit={submit} confirm={forwarder ? "Save addresses" : "Make forwarder"} busyLabel={forwarder ? "Saving…" : "Making…"} testId="forwarder-dialog">
    {!forwarder && <Field data-invalid={errors.name ? true : undefined}>
      <FieldLabel htmlFor="forwarder-name">Name, before the @</FieldLabel>
      <Input id="forwarder-name" dir="ltr" value={name} autoComplete="off" spellCheck={false} autoCapitalize="none" maxLength={320} aria-describedby="forwarder-address" aria-invalid={errors.name ? true : undefined}
        onChange={(e) => { setName(e.target.value); setErrors({ ...errors, name: undefined }); }} data-testid="forwarder-name" />
      <FieldDescription id="forwarder-address" className="wrap-anywhere">Address: <bdi translate="no">{address(local || "name", email.domain)}</bdi></FieldDescription>
      {errors.name && <FieldError data-testid="forwarder-name-error">{errors.name}</FieldError>}
    </Field>}
    <Field data-invalid={errors.to ? true : undefined}>
      <FieldLabel htmlFor="forwarder-to">Pass mail on to</FieldLabel>
      <Textarea id="forwarder-to" dir="ltr" rows={3} value={typed} autoComplete="off" spellCheck={false} autoCapitalize="none" inputMode="email" className="max-h-48" aria-describedby="forwarder-to-hint" aria-invalid={errors.to ? true : undefined}
        onChange={(e) => { setTyped(e.target.value); setErrors({ ...errors, to: undefined }); }} data-testid="forwarder-to" />
      <FieldDescription id="forwarder-to-hint">Whole addresses, one on each line, at most {maxForwardTo}.</FieldDescription>
      {errors.to && <FieldError className="wrap-anywhere" data-testid="forwarder-to-error">{errors.to}</FieldError>}
    </Field>
    <div role="status">{outside && <Alert variant="warning" data-testid="forward-elsewhere">
      <AlertTitle>Mail passed on to another provider may not arrive</AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-2 text-foreground">
        <div>It still shows the original sender, so a provider with strict checks, such as Gmail, may put it in spam or refuse it. Nobody is told when that happens.{keeps ? "" : " To keep a copy here, add one of this website's mailboxes too."}</div>
        <details>
          <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline pointer-coarse:py-3">Technical details</summary>
          <p className="mt-2">The envelope sender stays the original one (no SRS), so SPF fails at the other provider: the sender's domain does not name this server. DMARC then passes only by the sender's own DKIM signature. No bounce is sent when the other provider refuses the message. All websites on this server together pass on at most 1,000 messages an hour to one provider's domain; a message counts once there, however many of its addresses get a copy. The rest waits. What still waits after three days is dropped, and nobody is told.</p>
        </details>
      </AlertDescription>
    </Alert>}</div>
  </Shell>;
}

export function DeleteForwarderDialog({ email, forwarder, busy, problem, onClose, onDelete }: Common & { forwarder: Forwarder; onDelete: () => void }) {
  return <Shell title={<>Delete <bdi translate="no">{address(forwarder.name, email.domain)}</bdi>?</>}
    description={<>Its mail is no longer passed on. {newMailTo(email, forwarder.name)} Mail it passed on before stays where it went.</>}
    busy={busy} problem={problem} onClose={onClose} onSubmit={onDelete} confirm="Delete forwarder" busyLabel="Deleting…" cancel="Keep it" danger testId="delete-forwarder-dialog" />;
}

export function CatchAllDialog({ email, busy, problem, onClose, onSave }: Common & { onSave: (name: string) => void }) {
  return email.live ? <ChooseCatchAll email={email} busy={busy} problem={problem} onClose={onClose} onSave={onSave} />
    : <Shell title="Turn off the catch-all?" description={<>Mail for addresses of <bdi translate="no">{email.domain}</bdi> that do not exist is then refused, and the sender is told. While the website is suspended, no other mailbox can be chosen.</>}
      busy={busy} problem={problem} onClose={onClose} onSubmit={() => onSave("")} confirm="Turn off" busyLabel="Turning off…" cancel="Keep it" testId="catch-all-dialog" />;
}

function ChooseCatchAll({ email, busy, problem, onClose, onSave }: Common & { onSave: (name: string) => void }) {
  const [name, setName] = useState(() => { const now = localName(email.catch_all, email.domain); return email.mailboxes.some((m) => m.name === now) ? now : ""; });
  return <Shell title="Mail for addresses that do not exist" description={<>What happens to mail for an address of <bdi translate="no">{email.domain}</bdi> that is neither a mailbox nor a forwarder, a misspelled one for example.</>}
    busy={busy} problem={problem} onClose={onClose} onSubmit={() => onSave(name)} confirm="Save" busyLabel="Saving…" testId="catch-all-dialog">
    <Field>
      <FieldLabel htmlFor="catch-all-mailbox">This mail</FieldLabel>
      <NativeSelect id="catch-all-mailbox" className="w-full" value={name} onChange={(e) => setName(e.target.value)} aria-describedby="catch-all-hint" data-testid="catch-all-mailbox">
        <NativeSelectOption value="">is refused, and the sender is told</NativeSelectOption>
        {email.mailboxes.map((m) => <NativeSelectOption key={m.name} value={m.name}>goes to {address(m.name, email.domain)}</NativeSelectOption>)}
      </NativeSelect>
      <FieldDescription id="catch-all-hint">A mailbox chosen here also gets the spam sent to guessed addresses, which can be a lot and fills the mailbox.</FieldDescription>
    </Field>
  </Shell>;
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
    {!email.hosted && <MissingAddresses email={email} />}
  </Shell>;
}

export function DisableDialog({ email, busy, problem, onClose, onDisable }: Common & { onDisable: (domain: string) => void }) {
  const [typed, setTyped] = useState("");
  const count = email.mailboxes.length, forwarders = email.forwarders.length;
  const holds = [count && `${count} ${count === 1 ? "mailbox" : "mailboxes"}`, forwarders && `${forwarders} ${forwarders === 1 ? "forwarder" : "forwarders"}`].filter(Boolean).join(" and ");
  return <Shell title={<>Turn off email for <bdi translate="no">{email.domain}</bdi>?</>}
    description={`Every mailbox, message and forwarder is deleted${holds ? ` (${holds})` : ""}, and this cannot be undone. If the domain's MX record still points here, move it first: new mail is refused.`}
    busy={busy} problem={problem} onClose={onClose} onSubmit={() => onDisable(typed)} confirm="Delete all mail and turn off" busyLabel="Turning off…" cancel="Keep email on" danger disabled={typed !== email.domain} testId="disable-email-dialog">
    <Field>
      <FieldLabel htmlFor="disable-domain">Type <bdi translate="no" className="wrap-anywhere">{email.domain}</bdi> to confirm</FieldLabel>
      <Input id="disable-domain" dir="ltr" value={typed} autoComplete="off" spellCheck={false} autoCapitalize="none" onChange={(e) => setTyped(e.target.value)} data-testid="disable-domain" />
    </Field>
  </Shell>;
}
