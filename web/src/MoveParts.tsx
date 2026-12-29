import { useEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode, Ref } from "react";
import { cn } from "cn";
import { Check, Copy, Eye, EyeOff, ShieldAlert, ShieldCheck, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { ProblemAlert } from "@/components/problem-alert";
import { dateLabel } from "@/lib/api";
import { checkOptionalSSHPort, checkSourceHost, checkSourcePort, checkWHMAddress, checkWHMPort, checkWHMSecret } from "@/lib/migration-api";
import type { HostKey, MigrationSource, WHMCertificate, WHMLogin } from "@/lib/migration-api";
import type { MovePhp, PhpChoice } from "@/lib/migration-php";
import { problemBody } from "@/lib/move-page";
import type { MoveStep, NoteGroup } from "@/lib/move-page";
import type { Problem } from "@/NewWebsite";
import { BusyButton } from "@/websites/busy-button";

// Parts the "Move a website here" pages share: one step of a move as a
// card (step bar, title, one line, the form, How this works), the stop
// confirmation, a problem with its next step, a line to copy, the old
// server's SSH address and key to pick, the PHP choice for a website whose
// version this server does not have yet, and what a move leaves out, by
// part. The Email page connects to an old server with them too
// (email/MailMoveCard.tsx).

export const movePanel = "rounded-lg border border-border bg-card p-4 md:p-6";

// After a refused submit, focus goes to the first field with an error, so
// the person and a screen reader land on what to fix. Pass the ids of the
// invalid fields in order (false for a valid one).
export function focusFirst(...ids: (string | false | undefined)[]) {
  const id = ids.find(Boolean);
  if (id) requestAnimationFrame(() => document.getElementById(id)?.focus());
}

// Where the person is: on a phone the current step with "Step 2 of 5", from
// the sm width up every step's short title. A done step carries a check and
// "(done)" for a screen reader; the current one is aria-current="step".
export function StepBar({ steps, current }: { steps: readonly MoveStep[]; current: number }) {
  return <ol aria-label="Steps of the move" className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs" data-testid="move-steps">
    {steps.map((step, i) => <li key={step.title} aria-current={i === current ? "step" : undefined} className={cn("items-center gap-2", i === current ? "flex" : "hidden sm:flex")}>
      <span aria-hidden="true" className={cn("flex size-6 shrink-0 items-center justify-center rounded-full border font-medium tabular-nums",
        i < current ? "border-primary bg-primary text-primary-foreground" : i === current ? "border-primary text-primary" : "border-border text-muted-foreground")}>
        {i < current ? <Check className="size-4" /> : i + 1}
      </span>
      <span className={i === current ? "font-medium text-foreground" : "text-muted-foreground"}>
        {i === current && <span className="sm:hidden">Step {i + 1} of {steps.length}: </span>}{step.title}{i < current && <span className="sr-only"> (done)</span>}
      </span>
    </li>)}
  </ol>;
}

// The longer story behind the steps, folded away: one line per step, and
// anything else the move's kind needs said.
export function HowItWorks({ steps, children }: { steps: readonly MoveStep[]; children?: ReactNode }) {
  return <details className="text-sm" data-testid="move-how">
    <summary className="w-fit cursor-pointer py-1 text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">How this works</summary>
    <div className="mt-3 flex flex-col gap-3">
      <ol className="flex list-decimal flex-col gap-2 ps-6">
        {steps.map((step) => <li key={step.title}><span className="font-medium text-foreground">{step.title}:</span> {step.what}</li>)}
      </ol>
      {children && <div className="flex flex-col gap-2 text-foreground">{children}</div>}
    </div>
  </details>;
}

// One step of a move: the step bar, a title that takes focus when the step
// appears, at most one short line, what the step asks for, and How this
// works at the end, where it does not push the step's action down.
export function MoveStage({ steps, current, title, lead, headingRef, testId, how, children }: {
  steps: readonly MoveStep[]; current: number; title: ReactNode; lead?: ReactNode; headingRef: Ref<HTMLHeadingElement>; testId: string; how?: ReactNode; children: ReactNode;
}) {
  return <section className={`${movePanel} flex flex-col gap-6`} aria-labelledby={`${testId}-heading`} data-testid={testId}>
    <div className="flex flex-col gap-3">
      <StepBar steps={steps} current={current} />
      <div className="flex flex-col gap-1">
        <h2 id={`${testId}-heading`} ref={headingRef} tabIndex={-1} className="break-words text-pretty outline-none">{title}</h2>
        {lead && <p>{lead}</p>}
      </div>
    </div>
    {children}
    <HowItWorks steps={steps}>{how}</HowItWorks>
  </section>;
}

// Stopping a move throws away what was set up for it, so it asks first and
// names what goes. "Keep going" has focus, so Enter never stops by accident;
// Base UI returns focus to the Stop button when the dialog closes.
export function StopConfirm({ label, title, what, busy, onStop, testId }: { label: string; title: string; what: string; busy: boolean; onStop: () => void; testId: string }) {
  const [open, setOpen] = useState(false);
  return <Dialog open={open} onOpenChange={setOpen}>
    <DialogTrigger disabled={busy} render={<Button type="button" variant="destructive" data-testid={testId} />}>{label}</DialogTrigger>
    <DialogContent showCloseButton={false} data-testid={`${testId}-confirm`}>
      <DialogHeader>
        <DialogTitle>{title}</DialogTitle>
        <DialogDescription className="text-start">{what}</DialogDescription>
      </DialogHeader>
      <DialogFooter>
        <Button type="button" variant="outline" autoFocus onClick={() => setOpen(false)}>Keep going</Button>
        <Button type="button" variant="destructive" onClick={() => { setOpen(false); onStop(); }} data-testid={`${testId}-yes`}>{label}</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

// Every failure on the move pages is the panel's problem alert: what
// happened, why, the next step and Technical details closed, with Try again
// when running the step once more can help, and the page's own action
// (children) in the same row, right under the error. The heading is said
// once: a body that starts by saying it again in other words starts at its
// detail instead (problemBody). A name with no place to break (a database
// of 64 letters and _) wraps inside the card instead of pushing it wider.
export function ProblemBox({ problem, onRetry, children }: { problem: Problem; onRetry?: () => Promise<unknown>; children?: ReactNode }) {
  return <div className="min-w-0 [&_[data-slot=alert-description]]:wrap-anywhere">
    <ProblemAlert problem={{ ...problem, why: problemBody(problem.what, problem.why) }} onRetry={onRetry} testId="move-problem">{children}</ProblemAlert>
  </div>;
}

// What a move leaves out or changes, one folded group per part with its
// count; a group the person must act on (databases) is open from the
// start. render gives one item's words.
export function NoteGroups<T>({ groups, render, testId }: { groups: NoteGroup<T>[]; render: (item: T) => ReactNode; testId?: string }) {
  return <div className="flex flex-col gap-1" data-testid={testId}>
    {groups.map((g) => <details key={g.part} open={g.open} data-part={g.part} className="text-sm">
      <summary className="w-fit cursor-pointer py-1 font-medium text-foreground underline-offset-4 hover:underline">{g.label} <span className="font-normal text-muted-foreground tabular-nums">({g.items.length})</span></summary>
      <ul className="mt-1 mb-2 flex list-disc flex-col gap-2 ps-6 marker:text-muted-foreground">
        {g.items.map((item, i) => <li key={i} className="min-w-0 wrap-break-word text-foreground">{render(item)}</li>)}
      </ul>
    </details>)}
  </div>;
}

// A command or line to copy, with a button whose result is announced in a
// status bubble beside it (never inside the button, whose children are not
// announced). Copying again is allowed at any time.
export function CopyBlock({ id, label, value }: { id: string; label: string; value: string }) {
  const [message, setMessage] = useState("");
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const copy = async () => {
    window.clearTimeout(timer.current);
    setMessage("");
    let ok = true;
    try { await navigator.clipboard.writeText(value); } catch { ok = false; }
    requestAnimationFrame(() => setMessage(ok ? "Copied" : "Copy failed: select the text and copy it yourself"));
    timer.current = window.setTimeout(() => setMessage(""), 2500);
  };
  return <div className="flex flex-col gap-2">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <span id={`${id}-label`} className="text-sm font-medium">{label}</span>
      <span className="flex items-center gap-2">
        <span role="status" className="text-xs text-muted-foreground">{message}</span>
        <Button type="button" variant="outline" size="sm" onClick={() => void copy()} aria-describedby={`${id}-label`} data-testid={`${id}-copy`}><Copy aria-hidden="true" data-icon="inline-start" />Copy</Button>
      </span>
    </div>
    {/* A command reads left to right in any page direction. */}
    <pre id={id} tabIndex={0} dir="ltr" translate="no" aria-labelledby={`${id}-label`} className="overflow-x-auto rounded-lg border border-border bg-muted p-3 text-start font-mono text-xs whitespace-pre-wrap break-all text-foreground">{value}</pre>
  </div>;
}

// Where the old server answers over SSH: its name or address and the port.
// The errors show once the person pressed the button (touched). id begins
// the ids of the two inputs, which focusFirst goes to.
export function SSHAddressFields({ id, host, port, onHost, onPort, touched }: { id: string; host: string; port: string; onHost: (value: string) => void; onPort: (value: string) => void; touched: boolean }) {
  const hostProblem = touched ? checkSourceHost(host) : undefined, portProblem = touched ? checkSourcePort(port) : undefined;
  return <FieldGroup className="sm:flex-row">
    <Field data-invalid={Boolean(hostProblem)} className="sm:flex-1">
      <FieldLabel htmlFor={`${id}-host`}>Old server</FieldLabel>
      <FieldDescription id={`${id}-host-help`}>Host name or IPv4 address</FieldDescription>
      <Input id={`${id}-host`} name="host" value={host} onChange={(e) => onHost(e.target.value.trim())} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} inputMode="url" enterKeyHint="next"
        aria-invalid={Boolean(hostProblem)} aria-describedby={hostProblem ? `${id}-host-help ${id}-host-error` : `${id}-host-help`} data-testid="move-host" />
      {hostProblem && <FieldError id={`${id}-host-error`}>{hostProblem}</FieldError>}
    </Field>
    <Field data-invalid={Boolean(portProblem)} className="sm:max-w-32">
      <FieldLabel htmlFor={`${id}-port`}>SSH port</FieldLabel>
      <FieldDescription id={`${id}-port-help`}>Usually 22</FieldDescription>
      <Input id={`${id}-port`} name="port" value={port} onChange={(e) => onPort(e.target.value.trim())} inputMode="numeric" autoComplete="off" enterKeyHint="go"
        aria-invalid={Boolean(portProblem)} aria-describedby={portProblem ? `${id}-port-help ${id}-port-error` : `${id}-port-help`} data-testid="move-port" />
      {portProblem && <FieldError id={`${id}-port-error`}>{portProblem}</FieldError>}
    </Field>
  </FieldGroup>;
}

// The two things a person does on a cPanel server that is reached without a
// WHM login: run one line there as root, which lets this server's key in,
// and pick the SSH key that server prints. problem is what the caller shows
// of a failure, stop its way out.
export function AddKeyLine({ source, fingerprint, onFingerprint, busy, none, problem, stop, onConfirm }: {
  source: MigrationSource; fingerprint: string; onFingerprint: (fingerprint: string) => void; busy: boolean; none?: string; problem?: ReactNode; stop: ReactNode; onConfirm: () => void;
}) {
  return <>
    <CopyBlock id="move-install" label="1. Run this as root on the old server" value={source.install_command} />
    <form onSubmit={(event: FormEvent) => { event.preventDefault(); onConfirm(); }} className="flex flex-col gap-6">
      <FingerprintChoice keys={source.host_keys} value={fingerprint} onChange={onFingerprint} label="2. Pick the old server's SSH key" none={none} />
      {problem}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={!fingerprint || busy} data-testid="move-confirm-fp"><ShieldCheck aria-hidden="true" data-icon="inline-start" />{busy ? "Checking…" : "The fingerprint matches"}</Button>
        {stop}
      </div>
    </form>
  </>;
}

// ---- The WHM login ----------------------------------------------------------

// The login lives only in this state until it is sent; it is cleared once
// the connection is made, and never stored.
// address is filled in until the person types another one.
const emptyLogin = { token: "", password: "", ssh_port: "", tls_fingerprint: "" };
export function useWHMForm(address = "") {
  const [login, setLogin] = useState<Partial<WHMLogin> & typeof emptyLogin>(emptyLogin);
  const [secret, setSecret] = useState<"token" | "password">("token");
  const [shown, setShown] = useState(false);
  const [touched, setTouched] = useState(false);
  return {
    login: { address, ...login }, secret, shown, touched, setSecret, setShown, setTouched,
    change: (next: Partial<WHMLogin>) => setLogin((l) => ({ ...l, ...next })),
    empty: () => setLogin(emptyLogin),
  };
}

// The form for WHM's address and login. A certificate this server does not
// trust is shown in it, to compare and trust, before the login is sent. The
// one that was trusted stays pinned for this address: Try again and Connect
// reuse it, and changing the address forgets it. children are the buttons
// after its own. server: signing in again for the open connection to it, which
// asks for no address and no SSH port.
export function WHMLoginForm({ form, server, certificate, busy, label, problem, onConnect, onDismiss, children }: {
  form: ReturnType<typeof useWHMForm>; server?: string; certificate: WHMCertificate | undefined; busy: boolean; label: string; problem?: ReactNode; onConnect: (login: WHMLogin) => void; onDismiss: () => void; children?: ReactNode;
}) {
  const { login, secret, shown, touched, setSecret, setShown, setTouched, change } = form;
  // The certificate check replaces the Connect button that had focus, so
  // focus moves to its title: read first, then Tab reaches Trust.
  const certificateRef = useRef<HTMLDivElement>(null);
  useEffect(() => { if (certificate) certificateRef.current?.focus(); }, [certificate]);
  const secretId = secret === "token" ? "move-whm-token" : "move-whm-password";
  const addressProblem = server ? undefined : checkWHMAddress(login.address), secretProblem = checkWHMSecret(secret, secret === "token" ? login.token : login.password), sshPortProblem = server ? undefined : checkOptionalSSHPort(login.ssh_port);
  const port = login.whm_port ?? "2087", portProblem = server ? checkWHMPort(port) : undefined;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (addressProblem || secretProblem || sshPortProblem || portProblem) { focusFirst(Boolean(addressProblem) && "move-whm-address", Boolean(secretProblem) && secretId, Boolean(sshPortProblem) && "move-whm-ssh-port", Boolean(portProblem) && "move-whm-port"); return; }
    onConnect(login);
  };
  const trust = (tls_fingerprint: string) => { change({ tls_fingerprint }); onConnect({ ...login, tls_fingerprint }); };
  return <form noValidate onSubmit={submit} className="flex flex-col gap-6" autoComplete="off">
    {certificate && <Alert variant="warning" data-testid="move-certificate">
      <ShieldAlert aria-hidden="true" />
      <AlertTitle ref={certificateRef} tabIndex={-1} className="outline-none">Check WHM's certificate</AlertTitle>
      <AlertDescription className="flex flex-col gap-3">
        <div>This server does not trust it yet, so your login was not sent. cPanel's own certificate looks like this; so would another machine.</div>
        <div className="flex flex-col gap-1">
          <span className="font-medium">SHA-256 fingerprint</span>
          {/* Left to right in any page direction, or its pairs change places. */}
          <code dir="ltr" className="rounded-lg border border-border bg-card p-2 text-start font-mono text-xs break-all text-foreground" data-testid="move-certificate-fingerprint">{certificate.fingerprint}</code>
          <span className="text-xs break-all">{certificate.subject}</span>
        </div>
        <div><span className="font-medium">Next step:</span> In WHM, open Service Configuration › Manage Service SSL Certificates. Trust it only if the fingerprint is the same.</div>
        <div className="flex flex-wrap gap-2">
          <Button type="button" disabled={busy} onClick={() => trust(certificate.fingerprint)} data-testid="move-certificate-trust"><ShieldCheck aria-hidden="true" data-icon="inline-start" />Trust this certificate</Button>
          <Button type="button" variant="outline" disabled={busy} onClick={onDismiss}>Cancel</Button>
        </div>
      </AlertDescription>
    </Alert>}
    <FieldGroup>
      {!server && <Field data-invalid={touched && Boolean(addressProblem)}>
        <FieldLabel htmlFor="move-whm-address">WHM address</FieldLabel>
        <FieldDescription id="move-whm-address-help">Such as server1.example.com:2087</FieldDescription>
        <Input id="move-whm-address" name="whm-address" value={login.address} onChange={(e) => change({ address: e.target.value, tls_fingerprint: "" })} inputMode="url" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} enterKeyHint="next" required
          aria-invalid={touched && Boolean(addressProblem)} aria-describedby={touched && addressProblem ? "move-whm-address-help move-whm-address-error" : "move-whm-address-help"} data-testid="move-whm-address" />
        {touched && addressProblem && <FieldError id="move-whm-address-error">{addressProblem}</FieldError>}
      </Field>}
      <FieldSet>
        <FieldLegend variant="label">{server ? <>Sign in to WHM on <bdi translate="no" className="wrap-anywhere">{server}</bdi> as root with</> : "Sign in to WHM as root with"}</FieldLegend>
        <RadioGroup value={secret} onValueChange={(value) => { setSecret(value === "password" ? "password" : "token"); setShown(false); }} className="flex flex-col gap-2 sm:flex-row sm:gap-6">
          <Field orientation="horizontal"><RadioGroupItem value="token" id="move-whm-kind-token" data-testid="move-whm-kind-token" /><FieldLabel htmlFor="move-whm-kind-token" className="font-normal">An API token (recommended)</FieldLabel></Field>
          <Field orientation="horizontal"><RadioGroupItem value="password" id="move-whm-kind-password" data-testid="move-whm-kind-password" /><FieldLabel htmlFor="move-whm-kind-password" className="font-normal">Root's password</FieldLabel></Field>
        </RadioGroup>
      </FieldSet>
      <Field data-invalid={touched && Boolean(secretProblem)}>
        <FieldLabel htmlFor={secretId}>{secret === "token" ? "WHM API token" : "Root's password"}</FieldLabel>
        <FieldDescription id="move-whm-secret-help">{secret === "token" ? "In WHM: Development, Manage API Tokens, Generate Token. " : ""}Sifruno uses it in memory for this move only. It is never stored, logged or shown again.</FieldDescription>
        <div className="flex gap-2">
          {/* autocomplete off: this is another server's login, not one for this panel to save. */}
          <Input id={secretId} name={secretId} className={`min-w-0 flex-1`} type={shown ? "text" : "password"} value={secret === "token" ? login.token : login.password}
            onChange={(e) => change({ [secret]: e.target.value })} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} enterKeyHint="go" required
            aria-invalid={touched && Boolean(secretProblem)} aria-describedby={touched && secretProblem ? "move-whm-secret-help move-whm-secret-error" : "move-whm-secret-help"} data-testid="move-whm-secret" />
          <Button type="button" variant="outline" className="shrink-0" aria-pressed={shown} aria-controls={secretId} onClick={() => setShown((v) => !v)}>
            {shown ? <EyeOff aria-hidden="true" data-icon="inline-start" /> : <Eye aria-hidden="true" data-icon="inline-start" />}Show
          </Button>
        </div>
        {touched && secretProblem && <FieldError id="move-whm-secret-error">{secretProblem}</FieldError>}
      </Field>
      {server ? <Field data-invalid={touched && Boolean(portProblem)} className="max-w-40">
        <FieldLabel htmlFor="move-whm-port">WHM's port</FieldLabel>
        <Input id="move-whm-port" value={port} onChange={(e) => change({ whm_port: e.target.value.trim(), tls_fingerprint: "" })} inputMode="numeric" autoComplete="off"
          aria-invalid={touched && Boolean(portProblem)} aria-describedby={touched && portProblem ? "move-whm-port-error" : undefined} data-testid="move-whm-port" />
        {touched && portProblem && <FieldError id="move-whm-port-error">{portProblem}</FieldError>}
      </Field> : <details className="text-sm" open={Boolean(sshPortProblem && touched)}>
        <summary className="w-fit cursor-pointer py-1 text-muted-foreground hover:text-foreground">SSH port, if it is not 22</summary>
        <Field data-invalid={touched && Boolean(sshPortProblem)} className="mt-3 max-w-40">
          <FieldLabel htmlFor="move-whm-ssh-port">SSH port</FieldLabel>
          <Input id="move-whm-ssh-port" value={login.ssh_port} onChange={(e) => change({ ssh_port: e.target.value.trim() })} inputMode="numeric" autoComplete="off"
            aria-invalid={touched && Boolean(sshPortProblem)} aria-describedby={touched && sshPortProblem ? "move-whm-ssh-port-error" : undefined} />
          {touched && sshPortProblem && <FieldError id="move-whm-ssh-port-error">{sshPortProblem}</FieldError>}
        </Field>
      </details>}
    </FieldGroup>
    {problem}
    <div className="flex flex-wrap gap-2">
      {!certificate && <BusyButton type="submit" busy={busy} busyLabel={label} data-testid="move-whm-connect">{label}</BusyButton>}
      {children}
    </div>
  </form>;
}

// The SSH key of a server that was reached with its WHM login, which put
// this server's key there already: one fingerprint, and one button.
export function ConfirmHostKey({ hostKey, expires, busy, disabled, problem, stop, onConfirm }: { hostKey: HostKey; expires: string; busy: boolean; disabled: boolean; problem?: ReactNode; stop: ReactNode; onConfirm: () => void }) {
  return <form onSubmit={(event: FormEvent) => { event.preventDefault(); onConfirm(); }} className="flex flex-col gap-6">
    <div className="flex flex-col gap-2">
      <span className="text-sm font-medium">{hostKey.type} fingerprint</span>
      <code dir="ltr" className="rounded-lg border border-border bg-muted p-3 text-start font-mono text-xs break-all text-foreground" data-testid="move-fp">{hostKey.fingerprint}</code>
    </div>
    <details className="text-sm">
      <summary className="w-fit cursor-pointer py-1 text-muted-foreground hover:text-foreground">Check it on the old server yourself</summary>
      <p className="mt-2">As root there, run <code>ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code> (or the file of the type above). It prints the same fingerprint. If it does not, stop: something else answered at this address. The panel's key for this move expires {dateLabel(expires)}.</p>
    </details>
    {problem}
    <div className="flex flex-wrap gap-2">
      <Button type="submit" disabled={disabled || busy} data-testid="move-confirm-fp"><ShieldCheck aria-hidden="true" data-icon="inline-start" />{busy ? "Checking…" : "Confirm and continue"}</Button>
      {stop}
    </div>
  </form>;
}

// The old server's SSH keys as the panel read them, for the person to pick
// the one the old server prints. Nothing is sent before one is confirmed.
export function FingerprintChoice({ keys, value, onChange, label, none = "Stop the move." }: { keys: HostKey[]; value: string; onChange: (fingerprint: string) => void; label: string; none?: string }) {
  return <RadioGroup value={value} onValueChange={(next) => onChange(String(next))} aria-labelledby="move-fp-legend" aria-describedby="move-fp-help">
    <div id="move-fp-legend" className="text-sm font-medium">{label}</div>
    <p id="move-fp-help" className="text-sm">On the old server, run <code translate="no">ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code> and pick the same line. None matches? {none}</p>
    {keys.map((key) => <FieldLabel key={key.fingerprint} htmlFor={`fp-${key.type}`}>
      <Field orientation="horizontal">
        <RadioGroupItem value={key.fingerprint} id={`fp-${key.type}`} data-testid={`move-fp-${key.type}`} />
        <FieldContent>
          <FieldTitle>{key.type}</FieldTitle>
          <FieldDescription className="font-mono text-xs break-all text-start" translate="no">{key.fingerprint}</FieldDescription>
        </FieldContent>
      </Field>
    </FieldLabel>)}
  </RadioGroup>;
}

// The summary's PHP choice, shown only when the website's version is not
// installed here: install it first, so the website keeps it (the default),
// or run the nearest installed version, with a warning that the website
// may break. Nothing is installed until the move starts.
export function PhpChoiceField({ id, plan, choice, onChoice, disabled }: { id: string; plan: MovePhp; choice: PhpChoice; onChoice: (choice: PhpChoice) => void; disabled?: boolean }) {
  const nearest = plan.php_nearest;
  const chosen = choice === "nearest" && nearest ? "nearest" : "install";
  return <FieldSet className="gap-3 rounded-lg border border-border p-4" data-testid="move-php-choice" data-php={plan.php}>
    <FieldLegend id={`${id}-legend`} variant="label" className="mb-0">PHP {plan.php} is not on this server</FieldLegend>
    <FieldDescription className="text-start">Nothing is installed until you press Move.</FieldDescription>
    <RadioGroup value={chosen} onValueChange={(value) => onChoice(value === "nearest" ? "nearest" : "install")} disabled={disabled} aria-labelledby={`${id}-legend`}>
      <FieldLabel htmlFor={`${id}-install`}>
        <Field orientation="horizontal">
          <RadioGroupItem value="install" id={`${id}-install`} data-testid="move-php-install" />
          <FieldContent>
            <FieldTitle>Install PHP {plan.php} first (recommended)</FieldTitle>
            <FieldDescription className="text-start">The website keeps its version. Takes a few minutes; other websites can use it too.</FieldDescription>
          </FieldContent>
        </Field>
      </FieldLabel>
      {nearest && <FieldLabel htmlFor={`${id}-nearest`}>
        <Field orientation="horizontal">
          <RadioGroupItem value="nearest" id={`${id}-nearest`} data-testid="move-php-nearest" />
          <FieldContent>
            <FieldTitle>Use PHP {nearest}, already installed</FieldTitle>
            <FieldDescription className="text-start">Code written for PHP {plan.php} may not work on it.</FieldDescription>
          </FieldContent>
        </Field>
      </FieldLabel>}
    </RadioGroup>
    {!nearest && <FieldDescription className="text-start">No other PHP version is installed here, so the move installs PHP {plan.php}.</FieldDescription>}
    {chosen === "nearest" && <Alert variant="warning" role="status" data-testid="move-php-warning">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>The website may break on PHP {nearest}</AlertTitle>
      <AlertDescription>
        Cutover stays locked until you check the copy and accept it. You can install PHP {plan.php} later in the website's Settings.
      </AlertDescription>
    </Alert>}
  </FieldSet>;
}
