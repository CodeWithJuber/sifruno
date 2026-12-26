import { useEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode, RefObject } from "react";
import { Check, Copy, FingerprintPattern, LoaderCircle } from "lucide-react";
import { CodeField, codeError, PasswordField } from "@/CustomerLogin";
import { PanelTrustNote } from "@/components/panel-trust-note";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import type { Confirmation } from "@/lib/admins-api";
import { AuthError, beginPasskeyLogin, listPasskeys } from "@/lib/auth-api";
import { setupLinkURL } from "@/lib/customers-api";
import { formatDateTime } from "@/lib/format";
import { setupLinkHours, setupLinkWords } from "@/lib/new-customer";
import { credentialJSON, passkeySupport, requestOptions } from "@/lib/passkey";
import { copyOutcome } from "@/lib/setup-welcome";

// What the Admins page and a customer's people share: a dialog's form for one
// change, which asks for the signed-in login's own password and code or its
// passkey, and the one-time setup link such a change makes. An open browser
// alone changes nobody's sign-in.

export const Name = ({ children }: { children: string }) => <bdi className="text-foreground wrap-anywhere" translate="no">{children}</bdi>;

// Whether this login can confirm with a passkey: it has one, the panel takes
// passkeys at this address, and this browser can use them. Anything unknown
// is no: the password and code always work. again: a number that changes when
// it should be read once more, as when a dialog opens.
export function useOwnPasskey(username: string | undefined, again = 0): boolean {
  const [usable, setUsable] = useState(false);
  useEffect(() => {
    let live = true;
    if (!username) setUsable(false);
    else void Promise.all([listPasskeys(), passkeySupport()]).then(
      ([own, support]) => { if (live) setUsable(own.available && support.supported && own.items.some((item) => !item.blocked)); },
      () => { if (live) setUsable(false); },
    );
    return () => { live = false; };
  }, [username, again]);
  return usable;
}

export interface Proof { me: string; passkey: boolean }
export type Confirm = {
  // Begins this form's element ids and test ids: "admin", "person".
  id: string;
  // For test scripts: which change this is.
  action: string;
  // What is said when the change was not made, and the whole of a refusal.
  notDone: string;
  problem: (error: unknown) => Problem;
  // Checks the dialog's own field, puts focus there and says whether to stop.
  stop?: () => boolean;
  // Takes a refusal that belongs to the dialog's own field.
  takes?: (error: unknown) => boolean;
  // Told while an answer is awaited: the dialog stays open until it came,
  // since a setup link is in it and nowhere else.
  waiting: (value: boolean) => void;
  // proof: who confirms, and whether a passkey can. Without it the change
  // needs no confirmation: an admin's change to a customer's login.
} & ({ proof: Proof; send: (confirmation: Confirmation) => Promise<void> } | { proof?: undefined; send: () => Promise<void> });

// The change's words and fields, then the confirmation: this login's password
// and code, or its passkey. The submit button stays enabled; the checks run
// on submit and focus goes to the first field with a problem.
export function ConfirmForm({ confirm, title, description, children, label, busyLabel, icon, danger = false, keep = "Cancel", keepRef, onCancel }: {
  confirm: Confirm; title: ReactNode; description: ReactNode; children?: ReactNode; label: string; busyLabel: string; icon: ReactNode; danger?: boolean; keep?: string;
  keepRef?: RefObject<HTMLButtonElement | null>; onCancel: () => void;
}) {
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [fieldError, setFieldError] = useState<{ field: "current" | "code"; text: string }>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState<"code" | "passkey">();
  const { id, proof } = confirm;
  const wait = (value?: "code" | "passkey") => { setBusy(value); confirm.waiting(value !== undefined); };
  const refuse = (error: unknown) => {
    setCode("");
    if (!confirm.takes?.(error)) setProblem(confirm.problem(error));
  };
  const start = () => { if (busy || confirm.stop?.()) return false; setFieldError(undefined); setProblem(undefined); return true; };

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!start()) return;
    if (proof && !password) { setFieldError({ field: "current", text: "Enter the password you sign in with." }); document.getElementById(`${id}-confirm-password`)?.focus(); return; }
    if (proof && !/^[0-9]{6}$/.test(code)) { setFieldError({ field: "code", text: codeError }); document.getElementById(`${id}-confirm-code`)?.focus(); return; }
    wait("code");
    try { await (confirm.proof ? confirm.send({ current_password: password, totp_code: code }) : confirm.send()); }
    catch (error) { refuse(error); }
    finally { wait(); }
  };
  const usePasskey = async () => {
    if (!confirm.proof || !start()) return;
    wait("passkey");
    try {
      // Nothing has been changed yet when this fails.
      const begun = await beginPasskeyLogin().catch((error: unknown) => {
        setProblem({ what: confirm.notDone, why: error instanceof AuthError ? error.message : "The passkey step did not start.", next: "Use your password and code.", technical: error instanceof AuthError ? `HTTP ${error.status || "none"} (${error.code})` : "unknown error", status: 0 });
      });
      if (!begun) return;
      let credential: Record<string, unknown>;
      try { credential = credentialJSON(await navigator.credentials.get({ publicKey: requestOptions(begun.options) })); }
      catch (error) {
        const name = error instanceof Error ? error.name : "unknown error";
        // Cancelled by the person: nothing needs saying.
        if (name !== "NotAllowedError" && name !== "AbortError") setProblem({ what: confirm.notDone, why: "The browser could not use your passkey.", next: "Use your password and code.", technical: name, status: 0 });
        return;
      }
      await confirm.send({ ceremony: begun.ceremony, credential });
    } catch (error) { refuse(error); } finally { wait(); }
  };
  const spinner = <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />;
  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" aria-labelledby={`${id}-dialog-title`} data-testid={`${id}-form`} data-action={confirm.action}>
    <DialogHeader>
      <DialogTitle id={`${id}-dialog-title`} className="leading-snug wrap-anywhere">{title}</DialogTitle>
      <DialogDescription className="text-start">{description}</DialogDescription>
    </DialogHeader>
    {children}
    {proof && <FieldGroup className="gap-4" role="group" aria-labelledby={`${id}-confirm-title`}>
      <div className="flex flex-col gap-1 border-t border-border pt-4 text-sm">
        <h3 id={`${id}-confirm-title`} className="text-sm font-medium text-foreground">Confirm it is you</h3>
        <span className="text-muted-foreground">Your own password and code, for <Name>{proof.me}</Name>.</span>
      </div>
      <input type="text" name="username" autoComplete="username" value={proof.me} readOnly hidden />
      <PasswordField id={`${id}-confirm-password`} label="Your password" autoComplete="current-password" value={password} onChange={setPassword} error={fieldError?.field === "current" ? fieldError.text : undefined} testId={`${id}-confirm-password`} />
      <CodeField id={`${id}-confirm-code`} label="Your 6-digit code" hint="A code works once: wait for the next one if you have just used it." value={code} onChange={setCode} error={fieldError?.field === "code" ? fieldError.text : undefined} testId={`${id}-confirm-code`} />
      {proof.passkey && <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
        <span>Or, instead of both:</span>
        <Button type="button" variant="outline" disabled={Boolean(busy)} onClick={() => void usePasskey()} data-testid={`${id}-confirm-passkey`}>
          {busy === "passkey" ? spinner : <FingerprintPattern aria-hidden="true" data-icon="inline-start" />}{busy === "passkey" ? "Waiting for your passkey…" : `${label} with your passkey`}
        </Button>
      </div>}
    </FieldGroup>}
    {problem && <ProblemAlert problem={problem} testId={`${id}-problem`} />}
    <DialogFooter>
      <Button ref={keepRef} type="button" variant="outline" disabled={Boolean(busy)} onClick={onCancel} data-testid={`${id}-cancel`}>{keep}</Button>
      <Button type="submit" variant={danger ? "destructive" : "default"} disabled={Boolean(busy)} focusableWhenDisabled data-testid={`${id}-submit`}>{busy === "code" ? spinner : icon}{busy === "code" ? busyLabel : label}</Button>
    </DialogFooter>
  </form>;
}

// The link, shown once. The copy result goes to one role="status" region
// beside the button, which stays enabled so a failed copy can be retried; if
// the clipboard is refused, the link is selected for the keyboard. send: the
// form that emails it (EmailSetupLink), for an admin; otherwise copy is the
// only way it leaves the panel, and send at most says that sign-in is off
// (LinkOpensNothing). busy: that email is on its way.
export function SetupLinkOnce({ id, link, admin, onDone, send, busy = false }: { id: string; link: { username: string; setup_link: string; setup_expires_at: string | null }; admin: boolean; onDone: () => void; send?: ReactNode; busy?: boolean }) {
  const url = setupLinkURL(link.setup_link, window.location.origin);
  const words = setupLinkWords(link.username, link.setup_expires_at, formatDateTime);
  const field = useRef<HTMLInputElement>(null);
  const last = useRef("");
  const [message, setMessage] = useState("");
  const copy = async () => {
    let next: string;
    try { await navigator.clipboard.writeText(url); next = copyOutcome(true, ""); }
    catch { field.current?.focus(); field.current?.select(); next = copyOutcome(false, "The link"); }
    // The same words twice are announced twice.
    if (next === last.current) next += " ";
    last.current = next;
    setMessage("");
    requestAnimationFrame(() => setMessage(next));
  };
  const copied = message.startsWith("Copied");
  return <div className="grid gap-4" data-testid={`${id}-link`}>
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Send this link to <Name>{link.username}</Name></DialogTitle>
      <DialogDescription className="text-start">{words.purpose}</DialogDescription>
    </DialogHeader>
    <Field>
      <FieldLabel htmlFor={`${id}-link-value`}>Setup link</FieldLabel>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input id={`${id}-link-value`} ref={field} readOnly value={url} className="min-w-0 flex-1 font-mono" translate="no" spellCheck={false} autoComplete="off" onFocus={(event) => event.currentTarget.select()} aria-describedby={`${id}-link-lifetime`} data-testid={`${id}-link-value`} />
        <Button type="button" variant="outline" className="min-w-24" onClick={() => void copy()} data-testid={`${id}-link-copy`}>{copied ? <Check aria-hidden="true" data-icon="inline-start" /> : <Copy aria-hidden="true" data-icon="inline-start" />}Copy link</Button>
      </div>
      <FieldDescription id={`${id}-link-lifetime`} className="text-start">The panel shows it only now. It works once, for {setupLinkHours} hours{link.setup_expires_at && `, until ${formatDateTime(link.setup_expires_at)}`}. If it runs out, make a new one from their row.</FieldDescription>
      <span role="status" className={`min-h-5 text-sm ${message && !copied ? "text-destructive" : "text-muted-foreground"}`} data-testid={`${id}-link-status`}>{message}</span>
    </Field>
    {send}
    <div className="flex flex-col gap-1 text-sm">
      <h3 className="text-sm font-medium text-foreground">What to tell <Name>{link.username}</Name></h3>
      <ul className="m-0 flex list-disc flex-col gap-1 ps-5 text-muted-foreground">{words.tell.map((line) => <li key={line}>{line}</li>)}</ul>
    </div>
    <PanelTrustNote place="person-link" admin={admin} testId={`${id}-link-trust`} />
    <DialogFooter><Button type="button" disabled={busy} focusableWhenDisabled onClick={onDone} data-testid={`${id}-link-done`}>Done</Button></DialogFooter>
  </div>;
}
