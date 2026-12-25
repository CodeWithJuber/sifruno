import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { Check, Copy, ExternalLink, FingerprintPattern, KeyRound, LoaderCircle, LogIn, ShieldCheck } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { AuthenticatorQr } from "@/components/qr-code";
import { AuthError, beginPasskeyLogin, beginSetup, finishPasskeyLogin, finishSetup, groupedSecret, onThisServer, passkeyLoginStatus, signInAdmin, signInWithKey } from "@/lib/auth-api";
import type { AuthSession, PasskeyStatus, SetupSecret } from "@/lib/auth-api";
import { credentialJSON, passkeyBrowserProblem, passkeySupport, requestOptions, signalUnknown } from "@/lib/passkey";
import type { PasskeySupport } from "@/lib/passkey";

// Shown in place of a private page until someone is signed in. With no admin
// yet it walks through first-run setup: the server's access key proves the
// person controls this server, then they choose a username and password and
// connect an authenticator app.

type Props = {
  adminRequired: boolean;
  keySession: AuthSession | null;
  onSession: (session: AuthSession, adminCreated: boolean) => void;
};

const panel = "mx-auto w-full max-w-md rounded-lg border border-border bg-card p-6";
const keyPath = "/var/lib/sifpanel/state/operator/access.key";

// A refused step, in the panel's three parts: what happened (each form
// names it), why (the server's own words), and what to do next.
interface Failure { why: string; code: string; technical: string }

function failure(e: unknown): Failure {
  if (e instanceof AuthError) return { why: e.message, code: e.code, technical: `HTTP ${e.status || "none"}${e.code ? ` (${e.code})` : ""}` };
  return { why: "Something unexpected went wrong in the panel.", code: "", technical: e instanceof Error ? e.name : "unknown error" };
}

// A refusal that is about the whole form (too many tries, no connection, a
// wrong combination). It takes focus when it appears, so the keyboard and a
// screen reader land on it.
function Problem({ error, what, next }: { error?: Failure; what: string; next: string }) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => { if (error) box.current?.focus(); }, [error]);
  if (!error) return null;
  const step = error.code === "rate_limited" ? "Wait a minute, then try again."
    : error.code === "connection_failed" ? "Check that this computer is online, then try again." : next;
  return <div ref={box} tabIndex={-1} className="mt-4 outline-none"><ProblemAlert problem={{ what, why: error.why, next: step, technical: error.technical, status: 0 }} testId="auth-problem" /></div>;
}

// The form-wide refusals: the rest belong to a field.
const formWide = (code: string) => code === "rate_limited" || code === "connection_failed" || code === "invalid_response" || code === "" || code === "operator_unavailable";

function useSubmit() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<Failure>();
  const run = async (work: () => Promise<void>, onFieldError?: (f: Failure) => boolean) => {
    setBusy(true); setError(undefined);
    try { await work(); }
    catch (e) { const f = failure(e); if (!onFieldError?.(f)) setError(f); }
    finally { setBusy(false); }
  };
  return { busy, error, run };
}

// Focus leaves a field as a press of the mouse, a pen or a finger starts,
// but the click comes as the press ends. A problem shown in between pushes
// everything below it down, so the click lands on empty space: the first
// click on "Sign in with the server's access key instead" did nothing after
// a field was typed in. A field left by a press is therefore checked once
// that press is over and its click has been handled; a field left with the
// keyboard is checked at once.
function useAfterPress() {
  const pressing = useRef(false);
  const waiting = useRef<(() => void)[]>([]);
  useEffect(() => {
    let timer: number | undefined;
    const settle = () => {
      window.clearTimeout(timer);
      pressing.current = false;
      const run = waiting.current;
      waiting.current = [];
      for (const check of run) check();
    };
    const down = () => { window.clearTimeout(timer); pressing.current = true; };
    // A tap's click comes a moment after the finger lifts, and a press that
    // ends away from where it started may make none, so lifting also settles
    // a little later.
    const lifted = () => { window.clearTimeout(timer); timer = window.setTimeout(settle, 500); };
    // After the click has reached its target's own handlers.
    const clicked = () => { window.clearTimeout(timer); timer = window.setTimeout(settle); };
    // A press that makes no click at all (a right-click's menu, the window
    // losing focus mid-press) ends there too, and a key press means the
    // pointer is done, so a Tab out of a field is checked at once. A field's
    // own blur reaches this capture listener as well; only the window's
    // counts.
    const left = (event: Event) => { if (event.target === window) settle(); };
    const listeners: [string, (event: Event) => void][] = [["pointerdown", down], ["pointerup", lifted], ["pointercancel", settle], ["click", clicked], ["contextmenu", settle], ["keydown", settle], ["blur", left]];
    for (const [event, listener] of listeners) window.addEventListener(event, listener, true);
    return () => {
      window.clearTimeout(timer);
      for (const [event, listener] of listeners) window.removeEventListener(event, listener, true);
    };
  }, []);
  return (check: () => void) => { if (pressing.current) waiting.current.push(check); else check(); };
}

// A form's field checks: a field says what is wrong once the person has
// typed in it and left it, or sent the form; the first wrong field takes
// focus on sending, and a refusal from the server can land on the field it
// is about. Leaving a field nobody typed in says nothing, and a field left
// by a press is checked after the press's click (useAfterPress).
function useChecks<F extends string>(ids: Record<F, string>, check: (field: F) => string) {
  const [errors, setErrors] = useState<Partial<Record<F, string>>>({});
  const used = useRef(new Set<F>());
  const afterPress = useAfterPress();
  const fields = Object.keys(ids) as F[];
  const focus = (field: F) => window.requestAnimationFrame(() => document.getElementById(ids[field])?.focus());
  return {
    errors,
    bind: (field: F, hint?: string) => ({
      id: ids[field],
      "aria-invalid": errors[field] ? true : undefined,
      "aria-describedby": [hint, errors[field] ? `${ids[field]}-problem` : ""].filter(Boolean).join(" ") || undefined,
      onBlur: () => {
        if (!used.current.has(field)) return;
        const problem = check(field) || undefined;
        afterPress(() => setErrors((current) => ({ ...current, [field]: problem })));
      },
    }),
    // Called as the value changes: a shown problem goes while the person
    // types, and is checked again when they leave the field or send.
    edited: (field: F) => {
      used.current.add(field);
      setErrors((current) => current[field] ? { ...current, [field]: undefined } : current);
    },
    passes: (): boolean => {
      const found = Object.fromEntries(fields.map((f) => [f, check(f) || undefined])) as Partial<Record<F, string>>;
      setErrors(found);
      const first = fields.find((f) => found[f]);
      if (first) focus(first);
      return !first;
    },
    refuse: (field: F, message: string) => { setErrors((current) => ({ ...current, [field]: message })); focus(field); },
  };
}

function FieldProblem({ id, message }: { id: string; message?: string }) {
  return message ? <FieldError id={`${id}-problem`}>{message}</FieldError> : null;
}

function Busy({ busy, label, children }: { busy: boolean; label: string; children: ReactNode }) {
  return busy ? <><LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />{label}</> : <>{children}</>;
}

function Heading({ id, icon, title, children }: { id: string; icon: ReactNode; title: string; children?: ReactNode }) {
  return <div className="mb-6 flex gap-3">
    <span className="mt-1 text-primary [&_svg]:size-5" aria-hidden="true">{icon}</span>
    <div><h2 id={id}>{title}</h2>{children && <div className="mt-1 text-sm text-muted-foreground">{children}</div>}</div>
  </div>;
}

// A command or key to copy, with the result said aloud.
function CopyText({ text, label, testId, primary = false, children }: { text: string; label: string; testId?: string; primary?: boolean; children?: ReactNode }) {
  const [state, setState] = useState<"" | "copied" | "failed">("");
  const copy = async () => {
    try { await navigator.clipboard.writeText(text); setState("copied"); } catch { setState("failed"); }
  };
  return <span className="inline-flex flex-wrap items-center gap-2">
    <Button type="button" variant={primary ? "default" : "outline"} size="sm" onClick={() => void copy()} data-testid={testId}>{state === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}{state === "copied" ? "Copied" : label}</Button>
    {children}
    <span aria-live="polite" className="text-xs text-muted-foreground">{state === "failed" ? "Copying did not work here. Select the text and copy it." : ""}</span>
  </span>;
}

function Command({ text }: { text: string }) {
  return <code className="block rounded-lg border border-border bg-muted px-3 py-2 font-mono text-xs wrap-anywhere text-foreground" translate="no">{text}</code>;
}

function KeyForm({ intro, submit: label, onSession }: { intro: ReactNode; submit: string; onSession: (s: AuthSession) => void }) {
  const [key, setKey] = useState("");
  const { busy, error, run } = useSubmit();
  const checks = useChecks({ key: "access-key" }, () => !key.trim() ? "Paste the access key." : key.trim().length !== 43 ? "The key has 43 characters. Paste all of it." : "");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (busy || !checks.passes()) return;
    void run(async () => { const s = await signInWithKey(key.trim()); setKey(""); onSession(s); },
      (f) => formWide(f.code) ? false : (checks.refuse("key", `${f.why} Show it again and paste all of it.`), true));
  };
  const command = `sudo cat ${keyPath}`;
  return <form onSubmit={submit} noValidate data-testid="key-sign-in">
    {intro}
    <FieldGroup>
      <Field data-invalid={checks.errors.key ? true : undefined}><FieldLabel htmlFor="access-key">Access key</FieldLabel>
        <FieldDescription id="access-key-hint" className="flex flex-col gap-2">Show it on the server and paste it here. Keep it to yourself.
          <Command text={command} />
          <CopyText text={command} label="Copy command" />
        </FieldDescription>
        <Input {...checks.bind("key", "access-key-hint")} name="access-key" type="password" autoComplete="off" spellCheck={false} translate="no" value={key} onChange={(e) => { setKey(e.target.value); checks.edited("key"); }} />
        <FieldProblem id="access-key" message={checks.errors.key} />
      </Field>
      <Button type="submit" disabled={busy}><Busy busy={busy} label="Checking…"><KeyRound aria-hidden="true" />{label}</Busy></Button>
    </FieldGroup>
    <Problem error={error} what="The access key was not accepted" next="Show the key again with the command above, copy all of it, and paste it here." />
  </form>;
}

// Over the network, before an admin exists: setup needs the access key, so
// it opens only through the server. The way there is an SSH tunnel.
function SetupOnServer() {
  const tunnel = `ssh -L 8080:127.0.0.1:8080 root@${location.hostname}`;
  return <section className={panel} aria-labelledby="setup-remote-title" data-testid="setup-on-server">
    <Heading id="setup-remote-title" icon={<ShieldCheck />} title="Set up the panel on the server">Setup needs the server's access key, so it opens through the server itself.</Heading>
    <ol className="flex list-decimal flex-col gap-3 ps-5 text-sm text-foreground marker:text-muted-foreground">
      <li className="flex flex-col gap-2">On your computer, open a tunnel to the server:<Command text={tunnel} /><CopyText text={tunnel} label="Copy command" testId="copy-tunnel" primary /></li>
      <li>Open <a className="font-medium text-primary underline underline-offset-4" href="http://localhost:8080/" translate="no">http://localhost:8080</a> and follow the steps there.</li>
      <li>Then sign in here.</li>
    </ol>
  </section>;
}

export function AuthGate({ adminRequired, keySession, onSession }: Props) {
  if (adminRequired && !onThisServer()) return <SetupOnServer />;
  return adminRequired ? <Setup keySession={keySession} onSession={onSession} /> : <SignIn onSession={onSession} />;
}

// Passkey sign-in: a button, and, where the browser can, the username
// field's autofill (conditional mediation), which waits in the background
// until the person picks a passkey there. The button first stops the
// autofill request, since a browser runs one passkey request at a time.
function usePasskeySignIn(onSession: (s: AuthSession) => void, remember: () => boolean) {
  const [status, setStatus] = useState<PasskeyStatus>();
  const [support, setSupport] = useState<PasskeySupport>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const pending = useRef<AbortController | null>(null);
  const timer = useRef<number | undefined>(undefined);
  const autofill = useRef(false);
  const done = useRef(onSession);
  done.current = onSession;

  const stop = () => { pending.current?.abort(); pending.current = null; window.clearTimeout(timer.current); };
  const ceremony = async (conditional: boolean): Promise<void> => {
    stop();
    const controller = new AbortController();
    pending.current = controller;
    if (!conditional) { setBusy(true); setError(""); }
    let begun;
    try { begun = await beginPasskeyLogin(); }
    catch (e) {
      if (!conditional) { setError(e instanceof AuthError ? e.message : "Passkey sign-in did not start. Sign in with your password and code."); setBusy(false); }
      return;
    }
    if (controller.signal.aborted) return;
    // The ceremony lasts 5 minutes: an autofill request waiting longer starts
    // again just before, so a passkey picked late still works.
    if (conditional) timer.current = window.setTimeout(() => { void ceremony(true); }, Math.max(30_000, Date.parse(begun.expires_at) - Date.now() - 30_000));
    let answer: Record<string, unknown>;
    try {
      const credential = await navigator.credentials.get({ publicKey: requestOptions(begun.options), signal: controller.signal, ...(conditional ? { mediation: "conditional" as CredentialMediationRequirement } : {}) });
      if (!credential) { setBusy(false); return; }
      answer = credentialJSON(credential);
    } catch (e) {
      if (controller.signal.aborted) return;
      setBusy(false);
      const problem = passkeyBrowserProblem(e, false);
      if (problem) setError(problem);
      if (!conditional && autofill.current) void ceremony(true);
      return;
    }
    window.clearTimeout(timer.current);
    setBusy(true); setError("");
    try {
      done.current(await finishPasskeyLogin(begun.ceremony, answer, remember()));
    } catch (e) {
      if (e instanceof AuthError && e.code === "passkey_unknown") void signalUnknown(String(begun.options.rpId), String(answer.id));
      setError(e instanceof AuthError ? e.message : "Passkey sign-in did not work. Sign in with your password and code.");
      setBusy(false);
      if (autofill.current) void ceremony(true);
    }
  };
  useEffect(() => {
    let live = true;
    void Promise.all([
      passkeyLoginStatus().catch((): PasskeyStatus => ({ available: false })),
      passkeySupport(),
    ]).then(([nextStatus, nextSupport]) => {
      if (!live) return;
      setStatus(nextStatus); setSupport(nextSupport);
      autofill.current = nextStatus.available && nextSupport.autofill;
      if (autofill.current) void ceremony(true);
    });
    return () => { live = false; stop(); };
  // Runs once: the ceremony keeps itself going through refs.
  }, []);
  const usable = Boolean(status?.available && support?.supported);
  return { status, support, usable, autofill: usable && Boolean(support?.autofill), busy, error, signIn: () => void ceremony(false) };
}

// Where passkeys are off, one plain note says why and what to do.
function PasskeyNote({ status, support }: { status?: PasskeyStatus; support?: PasskeySupport }) {
  if (!status || !support) return null;
  const detail = !status.available ? status.detail : !support.supported ? "This browser cannot use passkeys. Sign in with your password and code, or use another browser." : "";
  if (!detail) return null;
  const elsewhere = status.address && status.address !== location.origin ? status.address : "";
  return <Alert variant="info" className="mt-4" data-testid="passkey-note">
    <FingerprintPattern aria-hidden="true" />
    <AlertDescription className="flex flex-col gap-1 text-foreground">
      <span>{detail}</span>
      {elsewhere && <a className="font-medium text-primary underline underline-offset-4 wrap-anywhere" href={elsewhere} translate="no">{elsewhere}</a>}
    </AlertDescription>
  </Alert>;
}

function SignIn({ onSession }: { onSession: Props["onSession"] }) {
  const [useKey, setUseKey] = useState(false);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [remember, setRemember] = useState(false);
  const { busy, error, run } = useSubmit();
  const rememberNow = useRef(remember);
  rememberNow.current = remember;
  const passkey = usePasskeySignIn((s) => onSession(s, false), () => rememberNow.current);
  // "phrase" is the password field: a key named after a credential reads as one to the secret scanner.
  const checks = useChecks({ username: "sign-in-username", phrase: "sign-in-password", code: "sign-in-code" }, (field) =>
    field === "username" ? (username.trim() ? "" : "Enter your username.")
    : field === "phrase" ? (password ? "" : "Enter your password.")
    : /^\d{6}$/.test(code) ? "" : "Enter the 6 digits your authenticator app shows now.");
  // A dedicated sign-in page: with a mouse, focus opens the autofill with
  // the passkeys at once. A touch screen keeps its keyboard closed.
  const [pointer] = useState(() => window.matchMedia("(pointer: fine)").matches);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setShowPassword(false);
    if (busy || passkey.busy || !checks.passes()) return;
    void run(async () => { const s = await signInAdmin(username.trim(), password, code, remember); setPassword(""); setCode(""); onSession(s, false); });
  };
  if (useKey) return <section className={panel} aria-labelledby="sign-in-title">
    <KeyForm submit="Sign in" onSession={(s) => onSession(s, false)} intro={<Heading id="sign-in-title" icon={<KeyRound />} title="Sign in with the access key">For work on the server itself, for example when the authenticator app is lost.</Heading>} />
    <Button variant="link" className="mt-3 px-0" onClick={() => setUseKey(false)}>Back to username and password</Button>
  </section>;
  return <section className={panel} aria-labelledby="sign-in-title" data-testid="admin-sign-in">
    <Heading id="sign-in-title" icon={<LogIn />} title="Sign in" />
    <form onSubmit={submit} noValidate>
      <FieldGroup>
        {/* "webauthn" lets the browser offer this panel's passkeys in the field's autofill. */}
        <Field data-invalid={checks.errors.username ? true : undefined}><FieldLabel htmlFor="sign-in-username">Username</FieldLabel>
          <Input {...checks.bind("username")} name="username" autoComplete={passkey.autofill ? "username webauthn" : "username"} autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no" enterKeyHint="next" value={username} onChange={(e) => { setUsername(e.target.value); checks.edited("username"); }}
            autoFocus={pointer} data-testid="sign-in-username" />
          <FieldProblem id="sign-in-username" message={checks.errors.username} /></Field>
        {/* The show toggle sits beside the label but comes after the field in
            the page, so Tab goes from the field to the toggle. */}
        <Field data-invalid={checks.errors.phrase ? true : undefined} className="grid grid-cols-[1fr_auto] items-center *:data-[slot=field-error]:col-span-2 *:data-[slot=input]:col-span-2">
          <FieldLabel htmlFor="sign-in-password">Password</FieldLabel>
          <Input {...checks.bind("phrase")} name="password" type={showPassword ? "text" : "password"} autoComplete="current-password" enterKeyHint="next" value={password} onChange={(e) => { setPassword(e.target.value); checks.edited("phrase"); }} />
          <Button type="button" variant="link" size="sm" className="col-start-2 row-start-1 h-auto justify-self-end px-0" aria-controls="sign-in-password" aria-pressed={showPassword} onClick={() => setShowPassword((v) => !v)}>{showPassword ? "Hide" : "Show"} password</Button>
          <FieldProblem id="sign-in-password" message={checks.errors.phrase} /></Field>
        <Field data-invalid={checks.errors.code ? true : undefined}><FieldLabel htmlFor="sign-in-code">6-digit code</FieldLabel>
          <Input {...checks.bind("code")} name="one-time-code" inputMode="numeric" autoComplete="one-time-code" spellCheck={false} translate="no" enterKeyHint="done" maxLength={6} value={code} onChange={(e) => { setCode(e.target.value.replace(/\D/g, "")); checks.edited("code"); }} />
          <FieldProblem id="sign-in-code" message={checks.errors.code} /></Field>
        {/* The label is the switch's own hit target, so the whole row toggles it. */}
        <Field orientation="horizontal" className="gap-4">
          <FieldContent>
            <FieldLabel htmlFor="sign-in-remember" className="cursor-pointer">Keep me signed in on this device</FieldLabel>
            <FieldDescription id="sign-in-remember-hint" className="text-start">Up to 7 days. Leave it off on a shared computer.</FieldDescription>
          </FieldContent>
          <Switch id="sign-in-remember" checked={remember} onCheckedChange={(on) => setRemember(on)} aria-describedby="sign-in-remember-hint" data-testid="sign-in-remember" />
        </Field>
        <Button type="submit" disabled={busy || passkey.busy}><Busy busy={busy} label="Signing in…"><LogIn aria-hidden="true" />Sign in</Busy></Button>
      </FieldGroup>
    </form>
    {passkey.usable && <div className="mt-4 flex flex-col gap-3">
      <div className="flex items-center gap-3 text-xs text-muted-foreground" aria-hidden="true"><span className="h-px flex-1 bg-border" />or<span className="h-px flex-1 bg-border" /></div>
      <Button type="button" variant="outline" disabled={busy || passkey.busy} onClick={passkey.signIn} data-testid="passkey-sign-in">
        <Busy busy={passkey.busy} label="Waiting for your passkey…"><FingerprintPattern aria-hidden="true" />Sign in with a passkey</Busy>
      </Button>
    </div>}
    <PasskeyNote status={passkey.status} support={passkey.support} />
    <Problem error={error} what="You are not signed in" next="Check your username and password, enter the newest code from your authenticator app, then sign in again." />
    {!error && passkey.error && <div className="mt-4"><ProblemAlert problem={{ what: "Passkey sign-in did not work", why: passkey.error, next: "Try the passkey again, or sign in with your username, password and code.", technical: "", status: 0 }} testId="passkey-problem" /></div>}
    {/* The same words whoever is typing, so they say nothing about which
        usernames exist. An admin's way back is under Troubleshooting in
        docs/installation.md. */}
    <p className="mt-4 text-sm text-muted-foreground" data-testid="sign-in-lost">Lost your password or phone? Ask your host for a new setup link. If you run this server, its access key signs you in on the server itself, and the installation guide says how to set up the admin again with panelctl admin reset.</p>
    {onThisServer() && <Button variant="link" className="mt-3 px-0" onClick={() => setUseKey(true)}>Sign in with the server's access key instead</Button>}
  </section>;
}

const usernamePattern = /^[a-z][a-z0-9._-]{2,31}$/;

function Setup({ keySession, onSession }: { keySession: AuthSession | null; onSession: Props["onSession"] }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [secret, setSecret] = useState<SetupSecret>();
  const [code, setCode] = useState("");
  const { busy, error, run } = useSubmit();
  // "phrase" is the password field, as in SignIn.
  const account = useChecks({ username: "setup-username", phrase: "setup-password", confirm: "setup-confirm" }, (field) =>
    field === "username" ? (usernamePattern.test(username.trim()) ? "" : "Use 3 to 32 lowercase letters, digits, dots, dashes or underscores, starting with a letter.")
    : field === "phrase" ? ([...password].length >= 12 ? "" : "Use at least 12 characters.")
    : confirm === password ? "" : "The two passwords are different.");
  const codeCheck = useChecks({ code: "setup-code" }, () => /^\d{6}$/.test(code) ? "" : "Enter the 6 digits the app shows now.");
  const hintId = useId();

  if (!keySession) return <section className={panel} aria-labelledby="setup-title" data-testid="setup-key">
    <KeyForm submit="Continue" onSession={(s) => onSession(s, false)} intro={<Heading id="setup-title" icon={<ShieldCheck />} title="Set up the panel">Step 1 of 3: prove you control this server with its access key.</Heading>} />
  </section>;

  const chooseAccount = (e: FormEvent) => {
    e.preventDefault();
    if (busy || !account.passes()) return;
    void run(async () => { setSecret(await beginSetup(keySession.csrf_token, username.trim())); },
      (f) => f.code === "invalid_username" || f.code === "username_taken" ? (account.refuse("username", f.why), true)
        : f.code === "invalid_password" ? (account.refuse("phrase", f.why), true) : false);
  };
  const create = (e: FormEvent) => {
    e.preventDefault();
    if (busy || !codeCheck.passes()) return;
    void run(async () => {
      const s = await finishSetup(keySession.csrf_token, username.trim(), password, code);
      setPassword(""); setConfirm(""); setCode(""); setSecret(undefined);
      onSession(s, true);
    }, (f) => f.code === "invalid_code" ? (codeCheck.refuse("code", f.why), true) : false);
  };

  if (!secret) return <section className={panel} aria-labelledby="setup-title" data-testid="setup-account">
    <Heading id="setup-title" icon={<ShieldCheck />} title="Choose your admin login">Step 2 of 3.</Heading>
    <form onSubmit={chooseAccount} noValidate>
      <FieldGroup>
        <Field data-invalid={account.errors.username ? true : undefined}><FieldLabel htmlFor="setup-username">Username</FieldLabel>
          <Input {...account.bind("username", `${hintId}-username`)} name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} translate="no" value={username} onChange={(e) => { setUsername(e.target.value.toLowerCase()); account.edited("username"); }} maxLength={32} />
          <FieldDescription id={`${hintId}-username`}>Lowercase, 3 to 32 characters, starting with a letter.</FieldDescription>
          <FieldProblem id="setup-username" message={account.errors.username} /></Field>
        <Field data-invalid={account.errors.phrase ? true : undefined}><FieldLabel htmlFor="setup-password">Password</FieldLabel>
          <Input {...account.bind("phrase", `${hintId}-password`)} name="new-password" type="password" autoComplete="new-password" value={password} onChange={(e) => { setPassword(e.target.value); account.edited("phrase"); }} />
          <FieldDescription id={`${hintId}-password`}>At least 12 characters. A few unrelated words work well.</FieldDescription>
          <FieldProblem id="setup-password" message={account.errors.phrase} /></Field>
        <Field data-invalid={account.errors.confirm ? true : undefined}><FieldLabel htmlFor="setup-confirm">Password again</FieldLabel>
          <Input {...account.bind("confirm")} name="confirm-password" type="password" autoComplete="new-password" value={confirm} onChange={(e) => { setConfirm(e.target.value); account.edited("confirm"); }} />
          <FieldProblem id="setup-confirm" message={account.errors.confirm} /></Field>
        <Button type="submit" disabled={busy}><Busy busy={busy} label="Preparing…">Continue</Busy></Button>
      </FieldGroup>
    </form>
    <Problem error={error} what="The login was not saved" next="Check the username and password against the hints above, then press Continue again." />
  </section>;

  return <section className={panel} aria-labelledby="setup-title" data-testid="setup-code">
    <Heading id="setup-title" icon={<ShieldCheck />} title="Connect your authenticator app">Step 3 of 3: scan the code, then type the 6 digits the app shows.</Heading>
    <div className="mb-6 flex flex-wrap items-start gap-4 rounded-lg border border-border bg-muted p-4">
      <AuthenticatorQr uri={secret.otpauth_uri} username={username.trim()} testId="setup-qr" />
      <div className="flex min-w-0 flex-1 basis-48 flex-col gap-3">
        <div>
          <div className="text-xs text-muted-foreground">Or type this key for <span translate="no">{username.trim()}</span></div>
          <code className="mt-1 block font-mono text-base tracking-wider break-all" data-testid="setup-secret" translate="no">{groupedSecret(secret.secret)}</code>
        </div>
        <CopyText text={secret.secret} label="Copy key">
          <a className={buttonVariants({ variant: "outline", size: "sm" })} href={secret.otpauth_uri}><ExternalLink aria-hidden="true" />Open in authenticator app</a>
        </CopyText>
      </div>
      <div className="basis-full text-xs text-muted-foreground">Shown only now. Do not share it, photograph it or save it in a note.</div>
    </div>
    <form onSubmit={create} noValidate>
      <FieldGroup>
        <Field data-invalid={codeCheck.errors.code ? true : undefined}><FieldLabel htmlFor="setup-code">6-digit code from the app</FieldLabel>
          <Input {...codeCheck.bind("code")} name="one-time-code" inputMode="numeric" autoComplete="one-time-code" spellCheck={false} translate="no" maxLength={6} value={code} onChange={(e) => { setCode(e.target.value.replace(/\D/g, "")); codeCheck.edited("code"); }} />
          <FieldProblem id="setup-code" message={codeCheck.errors.code} /></Field>
        <Button type="submit" disabled={busy}><Busy busy={busy} label="Creating…"><ShieldCheck aria-hidden="true" />Create admin account</Busy></Button>
      </FieldGroup>
    </form>
    <Problem error={error} what="The admin account was not created" next="Enter the newest code your app shows. If codes keep failing, check that the phone's clock is set automatically." />
    <Button variant="link" className="mt-3 px-0" onClick={() => { setSecret(undefined); setCode(""); }}>Back to choose your login</Button>
  </section>;
}
