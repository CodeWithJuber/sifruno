import { useCallback, useEffect, useRef, useState } from "react";
import { LanguageSetting } from "@/components/language-setting";
import type { FormEvent, ReactNode } from "react";
import { Link, Navigate, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import { CircleAlert, CircleCheck, LoaderCircle, UserRound } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { AddToApp } from "@/components/qr-code";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { ShowSecret } from "@/components/show-secret";
import { AuthError, currentSession, beginAuthenticatorChange, beginCustomerSetup, beginPasskey, changeOwnPassword, finishAuthenticatorChange, finishCustomerSetup, finishPasskey, finishPasswordReset, finishSignInLink, listPasskeys, openPasswordReset, removePasskey } from "@/lib/auth-api";
import type { AuthSession, CustomerSetupSecret, Passkey, PasskeyList, SetupSecret } from "@/lib/auth-api";
import { formatDateTime, formatRelative } from "@/lib/format";
import { creationOptions, credentialJSON, passkeyBrowserProblem, passkeySupport, signalAccepted, signalUnknown } from "@/lib/passkey";
import type { PasskeySupport } from "@/lib/passkey";
import { linkSecret } from "@/lib/customers-api";
import { listWebsites } from "@/lib/websites-api";
import { hostLabel, nextStepFor, serverWordsForCustomer } from "@/lib/your-host";
import { ownSessionsMode } from "@/lib/own-sessions";
import { alreadySetUp, bookmarkLine, copyOutcome, eachTimeNeeds, eachTimeTitle, lostLine, lostTitle, loginOffWords, missingLinkNext, newPasswordRefusal, nextTimeTitle, passkeyLine, setupRefusal, signInAddress, signInLinkRefusal, signInLinkStep, signedInAs, toAccount, toWebsites, welcomeHeading, welcomeWho, keepWelcome, keptWelcome, forgetWelcome } from "@/lib/setup-welcome";
import { useShell } from "@/shell/context";
import { useHostName, useRead } from "@/websites/state";
import { OwnSessions, SessionsLine } from "@/account/own-sessions";
import { PeopleSection } from "@/account/people";
import { BrandSettings } from "@/shell/Brand";
import { customerOf, peopleRoute } from "@/lib/customer-people";
import { useLanguage } from "@/hooks/use-language";
import { useRetry } from "@/hooks/use-retry";
import { t } from "@/lib/i18n";

// A customer's setup, which its link opens and which ends on a welcome, and
// Account, the signed-in person's own sign-in for admins and customers
// alike. The link's secret is read from the address's # once and then taken
// out of the address bar; it stays in memory only, like the password and
// the key. Coloured text uses div or span: the base styles colour <p>
// outside Tailwind's layers, as on the other new screens.

const card = "mx-auto flex w-full max-w-lg flex-col gap-5 rounded-lg border border-border bg-card p-4 md:p-6";
const section = "flex flex-col gap-4 rounded-lg border border-border bg-card p-4 md:p-6";
const loadWebsites = (signal: AbortSignal) => listWebsites({ signal });

// What stopped the setup. A step that needs the host names it, by its name
// when the admin set one (setupRefusal in lib/setup-welcome.ts).
function setupProblem(error: unknown, hostName?: string): Problem {
  if (!(error instanceof AuthError)) return { what: "Setup stopped", why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0 };
  return setupRefusal(error.status, error.code, error.message, hostName);
}

export function PasswordField({ id, label, value, onChange, error, hint, testId, autoComplete }: { id: string; label: string; value: string; onChange: (value: string) => void; error?: string; hint?: string; testId?: string; autoComplete: "new-password" | "current-password" }) {
  const [shown, setShown] = useState(false);
  const describedBy = [hint ? `${id}-hint` : "", error ? `${id}-error` : ""].filter(Boolean).join(" ") || undefined;
  return <Field data-invalid={error ? true : undefined}>
    <FieldLabel htmlFor={id}>{label}</FieldLabel>
    {hint && <FieldDescription id={`${id}-hint`} className="text-start">{hint}</FieldDescription>}
    <div className="flex gap-2">
      <Input id={id} name={autoComplete} type={shown ? "text" : "password"} autoComplete={autoComplete} enterKeyHint="next" required className="min-w-0 flex-1"
        value={value} onChange={(event) => onChange(event.target.value)} aria-invalid={error ? true : undefined} aria-describedby={describedBy} data-testid={testId} />
      <ShowSecret shown={shown} onToggle={setShown} controls={id} what={label.toLowerCase()} />
    </div>
    {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
  </Field>;
}

// One input for the current code, with its hint above it so the keyboard
// and autofill do not cover it.
export function CodeField({ id, label, hint, value, onChange, error, testId }: { id: string; label: string; hint?: string; value: string; onChange: (value: string) => void; error?: string; testId: string }) {
  const describedBy = [hint ? `${id}-hint` : "", error ? `${id}-error` : ""].filter(Boolean).join(" ") || undefined;
  return <Field data-invalid={error ? true : undefined}>
    <FieldLabel htmlFor={id}>{label}</FieldLabel>
    {hint && <FieldDescription id={`${id}-hint`} className="text-start">{hint}</FieldDescription>}
    <Input id={id} name="one-time-code" type="text" inputMode="numeric" autoComplete="one-time-code" enterKeyHint="done" pattern="[0-9]{6}" maxLength={6} required className="w-40 font-mono tracking-widest"
      value={value} onChange={(event) => onChange(event.target.value.replace(/\D/g, ""))} aria-invalid={error ? true : undefined}
      aria-describedby={describedBy} data-testid={testId} />
    {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
  </Field>;
}

export const codeError = "Enter the 6-digit code your app shows now.";
const tooShort = (value: string) => [...value].length < 12 ? "Use at least 12 characters. A few unrelated words work well." : undefined;

// ---- Setup ------------------------------------------------------------------

// The end of a setup: the login works and this browser is signed in with
// it. Before the customer goes on, what to keep for next time: the panel's
// address to sign in at, what each sign-in asks for, and who to ask when
// the phone or password is lost. Its heading takes focus when it appears.
// The copy result goes to one role="status" region beside the button; if
// the clipboard is refused, the address is selected for the keyboard.
function SetupWelcome({ username }: { username: string }) {
  const hostName = useHostName();
  const signedIn = useShell().viewer.session?.username === username;
  const address = signInAddress(window.location.href) ?? window.location.origin;
  const heading = useRef<HTMLHeadingElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const last = useRef("");
  const [copied, setCopied] = useState("");
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    const frame = window.requestAnimationFrame(() => heading.current?.focus());
    return () => window.cancelAnimationFrame(frame);
  }, []);
  const copy = async () => {
    let next: string;
    try { await navigator.clipboard.writeText(address); next = copyOutcome(true, "The address"); setFailed(false); }
    catch { field.current?.focus(); field.current?.select(); next = copyOutcome(false, "The address"); setFailed(true); }
    // The same words twice are announced twice.
    if (next === last.current) next += " ";
    last.current = next;
    setCopied("");
    window.requestAnimationFrame(() => setCopied(next));
  };
  return <section className={card} aria-labelledby="setup-welcome-heading" data-testid="customer-setup-welcome">
    <div className="flex min-w-0 flex-col gap-1">
      <h2 id="setup-welcome-heading" ref={heading} tabIndex={-1} className="outline-none" data-testid="setup-welcome-heading">{welcomeHeading}</h2>
      <span className="text-sm text-muted-foreground" data-testid="setup-welcome-who">{welcomeWho(signedIn)} <bdi translate="no" className="font-medium text-foreground">{username}</bdi>.</span>
    </div>
    <div className="flex flex-col gap-2">
      <h3 id="setup-welcome-next" className="text-sm font-medium">{nextTimeTitle}</h3>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input id="setup-welcome-address" ref={field} readOnly value={address} className="min-w-0 flex-1 font-mono" translate="no" spellCheck={false} autoComplete="off"
          aria-labelledby="setup-welcome-next" aria-describedby="setup-welcome-bookmark" onFocus={(event) => event.currentTarget.select()} data-testid="setup-welcome-address" />
        <Button type="button" variant="outline" className="w-fit" onClick={() => void copy()} data-testid="copy-panel-address">
          Copy address
        </Button>
      </div>
      <span role="status" className={`min-h-5 text-sm ${failed ? "text-destructive" : "text-muted-foreground"}`} data-testid="copy-panel-address-status">{copied}</span>
      <span id="setup-welcome-bookmark" className="text-sm text-muted-foreground" data-testid="setup-welcome-bookmark">{bookmarkLine}</span>
    </div>
    <div className="flex flex-col gap-2">
      <h3 className="text-sm font-medium">{eachTimeTitle}</h3>
      <ul className="m-0 flex list-disc flex-col gap-1 ps-5 text-sm text-foreground" data-testid="setup-welcome-needs">
        {eachTimeNeeds(username).map((need) => <li key={need.label}>{need.label}{need.value && <>: <bdi translate="no" className="font-medium">{need.value}</bdi></>}</li>)}
      </ul>
      <span className="text-sm text-muted-foreground" data-testid="setup-welcome-passkey">{passkeyLine}</span>
    </div>
    <div className="flex flex-col gap-2">
      <h3 className="text-sm font-medium">{lostTitle}</h3>
      <span className="text-sm text-foreground" data-testid="setup-welcome-lost">{lostLine(hostName)}</span>
    </div>
    <div className="flex flex-wrap gap-2">
      <Link to="/" className={cn(buttonVariants())} data-testid="setup-welcome-websites">{toWebsites}</Link>
      <Link to="/account" className={cn(buttonVariants({ variant: "outline" }))} data-testid="setup-welcome-account">{toAccount}</Link>
    </div>
  </section>;
}

// A finished setup, for the welcome (keepWelcome): kept for this tab, and in
// memory for this page when the browser refuses the tab's storage.
let welcomeInMemory: string | undefined;
const tabStorage = (): Storage | undefined => { try { return window.sessionStorage; } catch { return undefined; } };

// The secret in the address's # is taken out of it as soon as it is read, but
// the shell mounts these pages again when it learns who is signed in, or that
// a session ended. So it stays in memory for this tab until the link is used.
const openLinks = new Map<string, string>();
function useLinkSecret(): [string | undefined, () => void] {
  const [page] = useState(() => window.location.pathname);
  const [secret] = useState(() => {
    const read = linkSecret(window.location.hash);
    if (read) openLinks.set(page, read);
    return read ?? openLinks.get(page);
  });
  return [secret, useCallback(() => { openLinks.delete(page); }, [page])];
}

export function CustomerSetup() {
  const shell = useShell();
  const navigate = useNavigate();
  const hostName = useHostName();
  const [token, linkDone] = useLinkSecret();
  // Signing the new login in moves this page into the signed-in shell,
  // which mounts it again without the link; a reload or Back comes here
  // again. A new link starts a new setup, without the last one's welcome.
  const [welcome, setWelcome] = useState(() => token ? undefined : keptWelcome(tabStorage()) ?? welcomeInMemory);
  const [secret, setSecret] = useState<CustomerSetupSecret>();
  // What stopped the setup: a refusal is put into words as it is shown, so
  // the host's name, read after the refusal came, is used too.
  const [stopped, setStopped] = useState<{ error: unknown }>();
  const problem = stopped && setupProblem(stopped.error, hostName);
  // The server's words on a step that expired. The app needs a new entry then:
  // they are shown beside that entry, however many tries it takes to get it.
  const [expired, setExpired] = useState("");
  const { attempt, retry, settle } = useRetry();
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [fieldError, setFieldError] = useState<{ field: "password" | "code"; text: string }>();
  const [busy, setBusy] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);

  // The secret has been read: take it out of the address bar and history.
  useEffect(() => {
    if (window.location.hash) window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search);
  }, []);
  useEffect(() => {
    setStopped(undefined); setExpired("");
    if (!token) return;
    forgetWelcome(tabStorage());
    welcomeInMemory = undefined;
  }, [token]);
  useEffect(() => {
    if (!token) return;
    let live = true;
    beginCustomerSetup(token).then(
      (next) => {
        if (!live) return;
        setSecret(next); setCode(""); setStopped(undefined); heading.current?.focus();
        settle();
      },
      (error: unknown) => { if (live) { setStopped({ error }); settle(); } },
    );
    return () => { live = false; };
  }, [token, attempt, settle]);

  // The welcome is this login's: another session signed in here since
  // does not see it.
  const viewer = shell.viewer.session;
  if (welcome && (!viewer || viewer.username === welcome)) return <SetupWelcome username={welcome} />;

  if (!token) return <section className={card} aria-labelledby="setup-missing" data-testid="customer-setup-missing">
    <Alert variant="destructive">
      <CircleAlert aria-hidden="true" />
      <AlertTitle id="setup-missing">This page needs the whole setup link</AlertTitle>
      <AlertDescription className="flex flex-col gap-1">
        <span>The address has no setup code after the # sign. It may have been cut short when it was copied.</span>
        <span><span className="font-medium">Next step:</span> {missingLinkNext(hostName)}</span>
      </AlertDescription>
    </Alert>
    <div className="text-sm text-foreground" data-testid="setup-missing-sign-in">{alreadySetUp} <Link to="/" className="font-medium text-primary underline underline-offset-4 wrap-anywhere"><bdi translate="no">{window.location.origin}</bdi></Link>.</div>
  </section>;

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || !secret) return;
    const weak = tooShort(password);
    if (weak) { setFieldError({ field: "password", text: weak }); document.getElementById("customer-password")?.focus(); return; }
    if (!/^[0-9]{6}$/.test(code)) { setFieldError({ field: "code", text: codeError }); document.getElementById("customer-code")?.focus(); return; }
    setBusy(true); setFieldError(undefined); setStopped(undefined); setExpired("");
    try {
      const session = await finishCustomerSetup(token, password, code);
      linkDone(); setPassword(""); setCode("");
      // An admin whose sign-in was reset goes to the panel: the welcome is
      // written for a customer's login.
      if (session.role === "admin") {
        shell.setSession(session);
        void navigate({ to: "/", replace: true });
        return;
      }
      // The welcome first, then the session: the shell may mount this page
      // again as it signs the new login in, and the new page reads it.
      if (!keepWelcome(tabStorage(), secret.username)) welcomeInMemory = secret.username;
      setWelcome(secret.username);
      shell.setSession(session);
    } catch (error) {
      if (error instanceof AuthError && error.code === "invalid_password") { setFieldError({ field: "password", text: error.message }); document.getElementById("customer-password")?.focus(); }
      else if (error instanceof AuthError && error.code === "invalid_code") { setFieldError({ field: "code", text: error.message }); document.getElementById("customer-code")?.focus(); }
      else if (error instanceof AuthError && error.code === "setup_expired") { setSecret(undefined); setExpired(error.message); void retry(); }
      else setStopped({ error });
    } finally { setBusy(false); }
  };

  return <section className={card} aria-labelledby="customer-setup-heading" data-testid="customer-setup">
    <div className="flex flex-col">
      <h2 id="customer-setup-heading" ref={heading} tabIndex={-1} className="outline-none">{secret ? <>Set up <bdi translate="no">{secret.username}</bdi></> : "Opening your setup link…"}</h2>
    </div>
    {shell.viewer.session && <Alert variant="warning" data-testid="setup-replaces-session">
      <UserRound aria-hidden="true" />
      <AlertTitle>Someone is signed in to this browser</AlertTitle>
      <AlertDescription>Finishing signs this browser in as the new login and signs <bdi translate="no">{shell.viewer.session.username ?? "the current session"}</bdi> out.</AlertDescription>
    </Alert>}
    {expired && secret && <ProblemAlert problem={{ what: "The setup step expired", why: expired, next: "Add the new entry below to your app, then enter its code.", technical: "HTTP 409 (setup_expired)", status: 409 }} testId="customer-setup-expired" />}
    {/* "Try again" asks for an entry for the app. Once there is one, "Finish
        setup" is the button: another entry would make that one useless. */}
    {problem && <ProblemAlert problem={problem} onRetry={secret ? undefined : retry} testId="customer-setup-problem" />}
    {!secret && !problem && <div className="flex flex-col gap-3" aria-busy="true"><span className="sr-only">Checking the setup link…</span><Skeleton className="h-24 w-full" /><Skeleton className="h-10 w-full" /></div>}
    {secret && <form method="post" noValidate onSubmit={(event) => void submit(event)} aria-labelledby="customer-setup-heading">
      <FieldGroup className="gap-5">
        <div className="flex flex-col gap-2">
          <h3 className="text-sm font-medium">1. Add it to your authenticator app</h3>
          <span className="text-sm text-muted-foreground">Such as Google Authenticator, Microsoft Authenticator or 1Password.</span>
          <AddToApp entry={secret} username={secret.username} qrTestId="customer-setup-qr" keyTestId="customer-setup-secret" />
        </div>
        <h3 className="text-sm font-medium">2. Choose a password and enter the code</h3>
        {/* Password managers save the password with this username. */}
        <input type="text" name="username" autoComplete="username" value={secret.username} readOnly hidden />
        <PasswordField id="customer-password" label="Password" autoComplete="new-password" hint="At least 12 characters." value={password} onChange={setPassword}
          error={fieldError?.field === "password" ? fieldError.text : undefined} />
        <CodeField id="customer-code" label="6-digit code" value={code} onChange={setCode} error={fieldError?.field === "code" ? fieldError.text : undefined} testId="customer-setup-code" />
        <Button type="submit" className="w-fit" disabled={busy} data-testid="customer-setup-submit">
          {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Finishing…" : "Finish setup"}
        </Button>
      </FieldGroup>
    </form>}
  </section>;
}

// Whether the link has nothing more to give: the page then offers sign-in.
const linkEnded = (error: unknown) => error instanceof AuthError && (error.code === "reset_link_invalid" || error.code === "password_reset_off" || error.code === "password_changed");

// The new password is saved: the page that the shell mounts as it signs the
// login in goes to the websites, and does not ask for the link again.
let passwordChosen = false;

// Where the emailed link for a forgotten password lands. Opening it changes
// nothing: the password is saved with a code from the login's own
// authenticator app, and that signs this browser in.
export function NewPassword() {
  useLanguage();
  const shell = useShell();
  const navigate = useNavigate();
  const hostName = useHostName();
  const [token, linkDone] = useLinkSecret();
  const [username, setUsername] = useState("");
  const [stopped, setStopped] = useState<{ error: unknown }>();
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [fieldError, setFieldError] = useState<{ field: "password" | "code"; text: string }>();
  const [busy, setBusy] = useState(false);
  const { attempt, retry, settle } = useRetry();
  const heading = useRef<HTMLHeadingElement>(null);

  // The secret has been read: take it out of the address bar and history.
  useEffect(() => {
    if (window.location.hash) window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search);
  }, []);
  useEffect(() => {
    if (!token) return;
    let live = true;
    openPasswordReset(token).then(
      (link) => { if (live) { setUsername(link.username); setStopped(undefined); heading.current?.focus(); settle(); } },
      (error: unknown) => { if (live) { setStopped({ error }); settle(); } },
    );
    return () => { live = false; };
  }, [token, attempt, settle]);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || !token) return;
    const weak = tooShort(password);
    if (weak) { setFieldError({ field: "password", text: weak }); document.getElementById("new-password")?.focus(); return; }
    if (!/^[0-9]{6}$/.test(code)) { setFieldError({ field: "code", text: codeError }); document.getElementById("new-password-code")?.focus(); return; }
    setBusy(true); setFieldError(undefined); setStopped(undefined);
    try {
      const session = await finishPasswordReset(token, password, code);
      linkDone(); passwordChosen = true; setPassword(""); setCode("");
      shell.setSession(session);
      void navigate({ to: "/", replace: true });
    } catch (error) {
      if (error instanceof AuthError && error.code === "invalid_password") { setFieldError({ field: "password", text: error.message }); document.getElementById("new-password")?.focus(); }
      else if (error instanceof AuthError && error.code === "invalid_code") { setCode(""); setFieldError({ field: "code", text: error.message }); document.getElementById("new-password-code")?.focus(); }
      else {
        // The link has ended: the form has nothing left to send.
        if (linkEnded(error)) { linkDone(); setUsername(""); }
        setStopped({ error });
      }
    } finally { setBusy(false); }
  };

  if (!token && passwordChosen && shell.viewer.session) return <Navigate to="/" replace />;
  const ended = !token || linkEnded(stopped?.error);
  const problem = !token ? newPasswordRefusal(0, "", "The address has no code after the # sign. It may have been cut short when it was copied.", hostName)
    : stopped && (stopped.error instanceof AuthError ? newPasswordRefusal(stopped.error.status, stopped.error.code, stopped.error.message, hostName)
      : newPasswordRefusal(0, "", "Something unexpected went wrong in the panel.", hostName));
  return <section className={card} aria-labelledby="new-password-heading" data-testid="new-password">
    <h2 id="new-password-heading" ref={heading} tabIndex={-1} className="outline-none">{t("Choose a new password")}</h2>
    {username && shell.viewer.session && <Alert variant="warning" data-testid="new-password-replaces-session">
      <UserRound aria-hidden="true" />
      <AlertTitle>{t("Someone is signed in to this browser")}</AlertTitle>
      <AlertDescription>{t("Saving signs this browser in as {username} instead.", { username })}</AlertDescription>
    </Alert>}
    {problem && <ProblemAlert problem={problem} {...(!username && !ended ? { onRetry: retry } : {})} testId="new-password-problem">
      {ended && <Link to="/" className={buttonVariants({ variant: "outline", size: "sm" })} data-testid="new-password-go">{t("Go to sign-in")}</Link>}
    </ProblemAlert>}
    {!username && !problem && <div className="flex flex-col gap-3" aria-busy="true"><span className="sr-only">{t("Checking the link…")}</span><Skeleton className="h-10 w-full" /><Skeleton className="h-10 w-full" /></div>}
    {username && <form method="post" noValidate onSubmit={(event) => void submit(event)} aria-labelledby="new-password-heading">
      <FieldGroup className="gap-5">
        <div className="text-sm text-muted-foreground">{t("For the login {username}. Every other device signed in with it is signed out.", { username })}</div>
        {/* Password managers save the password with this username. */}
        <input type="text" name="username" autoComplete="username" value={username} readOnly hidden />
        <PasswordField id="new-password" label={t("New password")} autoComplete="new-password" hint={t("At least 12 characters.")} value={password} onChange={setPassword}
          error={fieldError?.field === "password" ? fieldError.text : undefined} testId="new-password-field" />
        <CodeField id="new-password-code" label={t("6-digit code")} hint={t("From your authenticator app, as when you sign in.")} value={code} onChange={setCode} error={fieldError?.field === "code" ? fieldError.text : undefined} testId="new-password-code" />
        <Button type="submit" className="w-fit" disabled={busy} data-testid="new-password-submit">
          {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? t("Saving…") : t("Save and sign in")}
        </Button>
      </FieldGroup>
    </form>}
  </section>;
}

// The link works once, so a second run of the effect (React's development
// double mount) must share the first request, not spend a new one.
const signingIn = new Map<string, ReturnType<typeof finishSignInLink>>();

// Where a link from the hosting control panel lands; the secret is in the
// address's #. With nobody signed in it signs the customer in and opens the
// website's page. With a session already, it asks first: the link replaces
// that session, and anyone can be sent a link.
export function CustomerSignIn() {
  const shell = useShell();
  const navigate = useNavigate();
  const hostName = useHostName();
  const [token, linkDone] = useLinkSecret();
  const [stopped, setStopped] = useState<Problem>();
  const [current, setCurrent] = useState<AuthSession>();
  const [go, setGo] = useState(false);

  // The secret has been read: take it out of the address bar and history,
  // before anything else, whatever is chosen next.
  useEffect(() => {
    if (window.location.hash) window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search);
  }, []);
  // Ask the server who is signed in; the shell may not have checked yet.
  useEffect(() => {
    if (!token) return;
    let live = true;
    currentSession().then((session) => {
      if (!live) return;
      if (signInLinkStep(true, session) === "ask" && session) setCurrent(session);
      else setGo(true);
    }, (error: unknown) => {
      if (live) setStopped(error instanceof AuthError ? signInLinkRefusal(error.status, error.code, error.message, hostName) : signInLinkRefusal(0, "connection_failed", "The panel could not check who is signed in.", hostName));
    });
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [token]);
  useEffect(() => {
    if (!token || !go) return;
    let live = true;
    const attempt = signingIn.get(token) ?? finishSignInLink(token);
    signingIn.set(token, attempt);
    attempt.then(async (session) => {
      if (!live) return;
      // The session cookie is set already, so the list can be read before
      // the shell switches to the signed-in view.
      const sites = await listWebsites().catch(() => []);
      const only = sites.length === 1 ? sites[0] : undefined;
      linkDone();
      void navigate(only ? { to: "/websites/sites/$accountId", params: { accountId: only.account_id } } : { to: "/websites" });
      shell.setSession(session);
    }, (error: unknown) => {
      if (live) setStopped(error instanceof AuthError ? signInLinkRefusal(error.status, error.code, error.message, hostName) : signInLinkRefusal(0, "", "Something unexpected went wrong in the panel.", hostName));
    });
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [token, go]);

  const problem = stopped ?? (signInLinkStep(Boolean(token), undefined) === "missing" ? signInLinkRefusal(0, "sign_in_link_invalid", "This page needs the whole sign-in link. The address has no code after the # sign.", hostName) : undefined);
  const asking = current && !go && !problem;
  return <section className={card} aria-labelledby="sign-in-link-heading" data-testid="sign-in-link">
    <h2 id="sign-in-link-heading" className="outline-none">{problem ? "Could not sign you in" : asking ? "Switch to the client's website?" : "Opening your website…"}</h2>
    {problem
      ? <ProblemAlert problem={problem} testId="sign-in-link-problem"><Link to="/" className={buttonVariants({ variant: "outline", size: "sm" })} data-testid="sign-in-link-go">Go to sign-in</Link></ProblemAlert>
      : asking
        ? <>
          <Alert variant="warning" data-testid="sign-in-link-ask">
            <UserRound aria-hidden="true" />
            <AlertTitle>You are signed in as <bdi translate="no">{signedInAs(current)}</bdi></AlertTitle>
            <AlertDescription>Opening this link signs you out and opens a client's website instead.</AlertDescription>
          </Alert>
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setGo(true)} data-testid="sign-in-link-continue">Continue</Button>
            <Button variant="outline" onClick={() => { linkDone(); void navigate({ to: "/" }); }} data-testid="sign-in-link-stay"><span>Stay signed in as <bdi translate="no">{signedInAs(current)}</bdi></span></Button>
          </div>
        </>
        : <div className="flex flex-col gap-3" aria-busy="true"><span className="sr-only">Signing you in…</span><Skeleton className="h-10 w-full" /></div>}
  </section>;
}

// ---- Account ----------------------------------------------------------------

// What went wrong with a change to the login, in the panel's three parts.
// The last step is the reader's: a customer's is its host, by its name when
// the admin set one; an admin's is a step it can take itself. Where the
// server's reason hands a step to whoever runs it, a customer reads its
// host there too. A customer whose login was turned off or removed cannot
// sign in again, so its step is its host (loginOffWords); an admin meets
// login_disabled only while viewing as a customer who was removed.
function changeProblem(error: unknown, what: string, customer: boolean, hostName?: string): Problem {
  if (!(error instanceof AuthError)) return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0 };
  const technical = `HTTP ${error.status || "none"}${error.code ? ` (${error.code})` : ""}`;
  const why = customer ? serverWordsForCustomer(error.message, hostName) : error.message;
  switch (error.code) {
    case "invalid_credentials": return { what, why, next: "Enter your current password and the newest code from your app, then try again.", technical, status: error.status };
    case "rate_limited": return { what, why, next: "Wait a minute, then try again.", technical, status: error.status };
    case "login_disabled": return customer ? { what, ...loginOffWords(hostName), technical, status: error.status } : { what, why, next: "Reload the page and sign in again.", technical, status: error.status };
    case "unauthorized": return { what, why, next: "Reload the page and sign in again.", technical, status: error.status };
    case "connection_failed": return { what, why, next: "Check that this device is online, then try again.", technical, status: 0 };
    default: return { what, why, next: `Reload the page and try again. ${nextStepFor(customer, "If it keeps failing, check the Sifruno services on this server.", `If it keeps failing, contact ${hostLabel(hostName)}.`)}`, technical, status: error.status };
  }
}

// changeProblem for whoever is signed in on this page.
function useChangeProblem(): (error: unknown, what: string) => Problem {
  const shell = useShell();
  const customer = shell.viewer.session?.role === "customer";
  const hostName = useHostName();
  return useCallback((error: unknown, what: string) => changeProblem(error, what, customer, hostName), [customer, hostName]);
}

// The person's passkeys and whether this browser and panel can add one.
// The browser's passkey manager is told which passkeys the panel still has,
// so removed ones stop being offered.
function usePasskeys() {
  const [list, setList] = useState<PasskeyList>();
  const [support, setSupport] = useState<PasskeySupport>();
  const [problem, setProblem] = useState<Problem>();
  const { attempt, retry, settle } = useRetry();
  // Read when the list fails, so a host name that arrives later is used.
  const latest = useChangeProblem();
  const problemOf = useRef(latest);
  problemOf.current = latest;
  const show = (next: PasskeyList) => { setList(next); void signalAccepted(next.rp_id, next.user_id, next.items.map((p) => p.credential_id)); };
  useEffect(() => {
    let live = true;
    void passkeySupport().then((next) => { if (live) setSupport(next); });
    listPasskeys().then(
      (next) => { if (live) { show(next); setProblem(undefined); settle(); } },
      (error: unknown) => { if (live) { setProblem(problemOf.current(error, "Your passkeys could not be loaded")); settle(); } },
    );
    return () => { live = false; };
  }, [attempt, settle]);
  const full = list ? list.items.length >= list.capacity : false;
  const canAdd = Boolean(list?.available && support?.supported && !full);
  return { list, support, problem, full, canAdd, reload: retry, show };
}

// A passkey: the current password and a code first, the rule a password
// change follows, then the device makes the passkey.
function AddPasskeyForm({ username, csrf, onAdded, onCancel }: { username: string; csrf: string; onAdded: (name: string) => void; onCancel: () => void }) {
  const [name, setName] = useState("");
  const [current, setCurrent] = useState("");
  const [code, setCode] = useState("");
  const [fieldError, setFieldError] = useState<{ field: "name" | "current" | "code"; text: string }>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const problemOf = useChangeProblem();
  const add = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const chosen = name.trim();
    if (!chosen || [...chosen].length > 64) { setFieldError({ field: "name", text: "Name it with 1 to 64 characters, such as the device it is on." }); document.getElementById("passkey-name")?.focus(); return; }
    if (!current) { setFieldError({ field: "current", text: "Enter the password you sign in with now." }); document.getElementById("passkey-current")?.focus(); return; }
    if (!/^[0-9]{6}$/.test(code)) { setFieldError({ field: "code", text: codeError }); document.getElementById("passkey-code")?.focus(); return; }
    setBusy(true); setFieldError(undefined); setProblem(undefined);
    try {
      const creation = await beginPasskey(csrf, current, code);
      setCurrent(""); setCode("");
      let answer: Record<string, unknown>;
      try {
        const credential = await navigator.credentials.create({ publicKey: creationOptions(creation.options) });
        if (!credential) throw new DOMException("No passkey", "NotAllowedError");
        answer = credentialJSON(credential);
      } catch (error) {
        setProblem({ what: "No passkey was added", why: passkeyBrowserProblem(error, true), next: "Enter your password and a new code to try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0 });
        return;
      }
      try {
        const added = await finishPasskey(csrf, chosen, answer);
        onAdded(added.name);
      } catch (error) {
        // The device holds a passkey the panel did not keep: let its
        // passkey manager drop it.
        const rp = creation.options.rp as { id?: unknown };
        void signalUnknown(String(rp.id ?? ""), String(answer.id ?? ""));
        setProblem(problemOf(error, "No passkey was added"));
      }
    } catch (error) {
      setProblem(problemOf(error, "No passkey was added"));
      setCode("");
    } finally { setBusy(false); }
  };
  return <form method="post" noValidate onSubmit={(event) => void add(event)} className="grid gap-4" aria-labelledby="passkey-add-title" data-testid="passkey-add-form">
    <DialogHeader>
      <DialogTitle id="passkey-add-title">Add a passkey</DialogTitle>
      <DialogDescription className="text-start">Sign in with your fingerprint, face or device PIN.</DialogDescription>
    </DialogHeader>
    <FieldGroup className="gap-4">
      <input type="text" name="username" autoComplete="username" value={username} readOnly hidden />
      <Field data-invalid={fieldError?.field === "name" ? true : undefined}>
        <FieldLabel htmlFor="passkey-name">Name</FieldLabel>
        <FieldDescription id="passkey-name-hint" className="text-start">The device or password manager it is saved in.</FieldDescription>
        <Input id="passkey-name" name="passkey-name" autoComplete="off" enterKeyHint="next" maxLength={64} required placeholder="Work laptop…"
          value={name} onChange={(event) => setName(event.target.value)} aria-invalid={fieldError?.field === "name" ? true : undefined}
          aria-describedby={fieldError?.field === "name" ? "passkey-name-hint passkey-name-error" : "passkey-name-hint"} data-testid="passkey-name" />
        {fieldError?.field === "name" && <FieldError id="passkey-name-error">{fieldError.text}</FieldError>}
      </Field>
      <PasswordField id="passkey-current" label="Current password" autoComplete="current-password" value={current} onChange={setCurrent} error={fieldError?.field === "current" ? fieldError.text : undefined} testId="passkey-password" />
      <CodeField id="passkey-code" label="6-digit code" value={code} onChange={setCode} error={fieldError?.field === "code" ? fieldError.text : undefined} testId="passkey-code" />
    </FieldGroup>
    {problem && <ProblemAlert problem={problem} testId="passkey-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      <Button type="submit" disabled={busy} data-testid="add-passkey">{busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Waiting for your device…" : "Add passkey"}</Button>
    </DialogFooter>
  </form>;
}

// A new password: the current one and a current code first, then the new
// one. Other sessions of this login are signed out; this one stays.
function PasswordForm({ username, csrf, onChanged, onCancel }: { username: string; csrf: string; onChanged: (message: string) => void; onCancel: () => void }) {
  const [current, setCurrent] = useState("");
  const [chosen, setChosen] = useState("");
  const [code, setCode] = useState("");
  const [fieldError, setFieldError] = useState<{ field: "current" | "new" | "code"; text: string }>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const problemOf = useChangeProblem();
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    if (!current) { setFieldError({ field: "current", text: "Enter the password you sign in with now." }); document.getElementById("password-current")?.focus(); return; }
    const weak = tooShort(chosen) ?? (chosen === current ? "The new password is the same as the current one. Choose a different one." : undefined);
    if (weak) { setFieldError({ field: "new", text: weak }); document.getElementById("password-new")?.focus(); return; }
    if (!/^[0-9]{6}$/.test(code)) { setFieldError({ field: "code", text: codeError }); document.getElementById("password-code")?.focus(); return; }
    setBusy(true); setFieldError(undefined); setProblem(undefined);
    try {
      const result = await changeOwnPassword(csrf, current, code, chosen);
      const ended = result.other_sessions_ended;
      onChanged(`Your password was changed.${ended === 0 ? "" : ended === 1 ? " 1 other session was signed out." : ` ${ended} other sessions were signed out.`}`);
    } catch (error) {
      if (error instanceof AuthError && error.code === "invalid_password") setFieldError({ field: "new", text: error.message });
      else setProblem(problemOf(error, "Your password was not changed"));
      setCode(""); setBusy(false);
    }
  };
  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" aria-labelledby="password-title" data-testid="account-password-form">
    <DialogHeader>
      <DialogTitle id="password-title">Change password</DialogTitle>
      <DialogDescription className="text-start">Your other sessions are signed out. This one stays.</DialogDescription>
    </DialogHeader>
    <FieldGroup className="gap-4">
      {/* Password managers update the saved password for this username. */}
      <input type="text" name="username" autoComplete="username" value={username} readOnly hidden />
      <PasswordField id="password-current" label="Current password" autoComplete="current-password" value={current} onChange={setCurrent} error={fieldError?.field === "current" ? fieldError.text : undefined} testId="current-password" />
      <PasswordField id="password-new" label="New password" autoComplete="new-password" hint="At least 12 characters, not your username." value={chosen} onChange={setChosen} error={fieldError?.field === "new" ? fieldError.text : undefined} testId="new-password" />
      <CodeField id="password-code" label="6-digit code" value={code} onChange={setCode} error={fieldError?.field === "code" ? fieldError.text : undefined} testId="password-code" />
    </FieldGroup>
    {problem && <ProblemAlert problem={problem} testId="password-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      <Button type="submit" disabled={busy} data-testid="change-password-submit">{busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Changing…" : "Change password"}</Button>
    </DialogFooter>
  </form>;
}

// A new authenticator app: the current password and a code from the app in
// use, then the new entry, then a code from the new app. The old app works
// until the last step; other sessions stay signed in.
function AuthenticatorForm({ username, csrf, onChanged, onCancel }: { username: string; csrf: string; onChanged: (message: string) => void; onCancel: () => void }) {
  const [current, setCurrent] = useState("");
  const [code, setCode] = useState("");
  const [secret, setSecret] = useState<SetupSecret>();
  const [newCode, setNewCode] = useState("");
  const [fieldError, setFieldError] = useState<{ field: "current" | "code" | "new"; text: string }>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const problemOf = useChangeProblem();
  const keyHeading = useRef<HTMLHeadingElement>(null);
  const begin = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    if (!current) { setFieldError({ field: "current", text: "Enter the password you sign in with now." }); document.getElementById("authenticator-current")?.focus(); return; }
    if (!/^[0-9]{6}$/.test(code)) { setFieldError({ field: "code", text: codeError }); document.getElementById("authenticator-code")?.focus(); return; }
    setBusy(true); setFieldError(undefined); setProblem(undefined);
    try {
      const next = await beginAuthenticatorChange(csrf, current, code);
      setCurrent(""); setCode(""); setSecret(next);
      window.requestAnimationFrame(() => keyHeading.current?.focus());
    } catch (error) {
      setProblem(problemOf(error, "No new entry was made"));
      setCode("");
    } finally { setBusy(false); }
  };
  const finish = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || !secret) return;
    if (!/^[0-9]{6}$/.test(newCode)) { setFieldError({ field: "new", text: "Enter the 6-digit code the new entry shows now." }); document.getElementById("authenticator-new-code")?.focus(); return; }
    setBusy(true); setFieldError(undefined); setProblem(undefined);
    try {
      await finishAuthenticatorChange(csrf, newCode);
      onChanged("Your codes now come from the new app. You can delete the old entry.");
    } catch (error) {
      if (error instanceof AuthError && error.code === "invalid_code") setFieldError({ field: "new", text: error.message });
      else if (error instanceof AuthError && error.code === "authenticator_change_expired") { setSecret(undefined); setProblem({ what: "The new entry expired", why: error.message, next: "Enter your password and a code from the app you use now to get a new one.", technical: `HTTP ${error.status} (${error.code})`, status: error.status }); }
      else setProblem(problemOf(error, "The new app was not saved"));
      setNewCode(""); setBusy(false);
    }
  };
  const footer = (submit: ReactNode) => <DialogFooter>
    <Button type="button" variant="outline" disabled={busy} onClick={onCancel} data-testid="authenticator-cancel">{secret ? "Keep the current app" : "Cancel"}</Button>
    {submit}
  </DialogFooter>;
  return <div className="grid gap-4" data-testid="account-authenticator">
    <DialogHeader>
      <DialogTitle>Move to a new phone or app</DialogTitle>
      <DialogDescription className="text-start">The app you use now works until the new one is set.</DialogDescription>
    </DialogHeader>
    {problem && <ProblemAlert problem={problem} testId="authenticator-problem" />}
    {!secret ? <form method="post" noValidate onSubmit={(event) => void begin(event)} className="grid gap-4" aria-label="Confirm it is you" data-testid="authenticator-begin-form">
      <FieldGroup className="gap-4">
        <input type="text" name="username" autoComplete="username" value={username} readOnly hidden />
        <PasswordField id="authenticator-current" label="Current password" autoComplete="current-password" value={current} onChange={setCurrent} error={fieldError?.field === "current" ? fieldError.text : undefined} testId="authenticator-password" />
        <CodeField id="authenticator-code" label="6-digit code from the app you use now" value={code} onChange={setCode} error={fieldError?.field === "code" ? fieldError.text : undefined} testId="authenticator-code" />
      </FieldGroup>
      {footer(<Button type="submit" disabled={busy} data-testid="authenticator-begin">{busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Checking…" : "Continue"}</Button>)}
    </form> : <form method="post" noValidate onSubmit={(event) => void finish(event)} className="grid gap-4" aria-label="Confirm the new app" data-testid="authenticator-finish-form">
      <h3 ref={keyHeading} tabIndex={-1} className="m-0 text-sm font-medium outline-none">Add this entry to the new app</h3>
      <AddToApp entry={secret} username={username} qrTestId="authenticator-qr" keyTestId="authenticator-secret" />
      <CodeField id="authenticator-new-code" label="6-digit code from the new app" hint="From the entry you just added." value={newCode} onChange={setNewCode} error={fieldError?.field === "new" ? fieldError.text : undefined} testId="authenticator-new-code" />
      {footer(<Button type="submit" disabled={busy} data-testid="authenticator-finish">{busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Saving…" : "Use the new app"}</Button>)}
    </form>}
  </div>;
}

type AccountDialog = "passkey" | "password" | "authenticator";

// Account: who is signed in and the login's sign-in methods (passkeys,
// password, authenticator app), each changed in a dialog; for a customer,
// the websites the login manages. Admins and customers use the same page.
// A customer also sees where its login is signed in and signs other
// browsers out; an admin's sessions are on Security. An admin viewing as a
// customer sees the customer's websites but not its login or its sessions,
// which are the customer's own; a session opened with the server's access
// key has no password to change.
export function CustomerAccount() {
  const shell = useShell();
  const session = shell.viewer.session;
  const listed = shell.viewer.restricted;
  // The same read and the same words as the Websites page: a customer's
  // next step names its host.
  const websites = useRead(undefined, loadWebsites, "Your websites could not be loaded.", listed);
  const sites = websites.data;
  const sitesProblem = websites.problem;
  const problemOf = useChangeProblem();
  const hostName = useHostName();
  const [dialog, setDialog] = useState<AccountDialog>();
  const [open, setOpen] = useState(false);
  const [round, setRound] = useState(0);
  const [done, setDone] = useState("");
  const [target, setTarget] = useState<Passkey>();
  const [removing, setRemoving] = useState(false);
  const [removeProblem, setRemoveProblem] = useState<Problem>();
  const own = Boolean(session?.username) && !session?.view_as;
  const passkeys = usePasskeys();
  const methodsHeading = useRef<HTMLHeadingElement>(null);

  if (!session) return null;
  const name = session.view_as ?? session.username ?? "";
  const customer = session.role === "customer";
  const sessionsMode = ownSessionsMode(session, shell.viewer.can);
  const openDialog = (next: AccountDialog) => { setDone(""); setDialog(next); setRound((value) => value + 1); setOpen(true); };
  const finished = (message: string) => { setOpen(false); setDone(message); };
  const remove = async () => {
    if (!target || removing || !session) return;
    setRemoving(true); setRemoveProblem(undefined);
    try {
      passkeys.show(await removePasskey(session.csrf_token, target.id));
      setDone(`Removed the passkey ${target.name}. It no longer signs in.`);
      setTarget(undefined);
      window.requestAnimationFrame(() => methodsHeading.current?.focus());
    } catch (error) {
      setRemoveProblem(problemOf(error, "The passkey was not removed"));
      setTarget(undefined);
    } finally { setRemoving(false); }
  };
  const list = passkeys.list;
  // The list itself says how many there are.
  const passkeyState = !list ? (passkeys.problem ? undefined : "Reading…") : list.items.length === 0 ? "None yet. A passkey signs you in with your fingerprint, face or device PIN." : undefined;
  const passkeyNote = list && !list.available ? null : list?.available && passkeys.support && !passkeys.support.supported ? "This browser cannot make passkeys. Try another browser or your phone." : passkeys.full ? `This login has ${list?.capacity} passkeys, the most it can have. Remove one to add another.` : "";

  return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="customer-account">
    {/* Always in the page, so a message is announced when it appears. */}
    <div role="status" className="text-sm text-foreground" data-testid="account-changed">{done && <Alert variant="success" role={undefined}><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{done}</AlertTitle></Alert>}</div>
    <LanguageSetting />
    <SettingRows labelledBy="account-methods" testId={own ? "account-passkeys" : undefined}>
      <div className="flex flex-col gap-1 py-4">
        <h2 id="account-methods" ref={methodsHeading} tabIndex={-1} className="outline-none">{own ? "How you sign in" : "Your login"}</h2>
        <div className="text-sm text-muted-foreground wrap-anywhere" data-testid="account-username">{name ? <>Signed in as <bdi translate="no" className="font-medium text-foreground">{name}</bdi></> : "Signed in with the access key"}</div>
        {session.person && <div className="text-sm text-muted-foreground" data-testid="account-person">You sign in for <bdi className="text-foreground" translate="no">{customerOf(name)}</bdi> and reach its websites. Only its own login can add or remove people.</div>}
        {customer && <div className="text-sm text-muted-foreground" data-testid="account-lost">Lost your phone or password? Ask {session.person ? <>whoever signs in as <bdi translate="no">{customerOf(name)}</bdi>, or {hostLabel(hostName)},</> : hostLabel(hostName)} for a new setup link.</div>}
        {session.view_as && <div className="text-sm text-muted-foreground" data-testid="account-view-as-note">Its password and authenticator app belong to <bdi translate="no">{session.view_as}</bdi>. Go back to your admin view to change yours.</div>}
        {!session.username && <div className="text-sm text-muted-foreground" data-testid="account-key-note">The access key has no password or authenticator app. Sign in with your admin username to change those.</div>}
      </div>
      {own && session.username && <>
        <SettingRow testId="method-passkeys" title="Passkeys" state={passkeyState}
          below={<>
            {passkeys.problem && <ProblemAlert problem={passkeys.problem} onRetry={passkeys.reload} testId="passkeys-load-problem" />}
            {!list && !passkeys.problem && <div aria-busy="true"><span className="sr-only">Loading your passkeys…</span><Skeleton className="h-10 w-full" /></div>}
            {list && !list.available && list.detail && <div className="flex flex-col gap-1 text-sm text-muted-foreground" data-testid="passkeys-unavailable">
              <span>{list.detail}</span>
              {list.address && list.address !== location.origin && <a className="font-medium text-primary underline underline-offset-4 wrap-anywhere" href={list.address} translate="no">{list.address}</a>}
            </div>}
            {passkeyNote && <div className="text-sm text-muted-foreground" data-testid="passkeys-browser-note">{passkeyNote}</div>}
            {list && list.items.length > 0 && <ul role="list" className="divide-y divide-border border-t border-border" data-testid="passkeys-list">
              {list.items.map((passkey) => <li key={passkey.id} className="flex items-center justify-between gap-3 py-2 last:pb-0" data-testid="passkey-row" data-name={passkey.name}>
                <div className="flex min-w-0 flex-col gap-1">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <span className="text-sm text-foreground wrap-anywhere">{passkey.name}</span>
                    {passkey.blocked && <Badge variant="destructive">Blocked</Badge>}
                  </div>
                  <div className="text-xs text-muted-foreground tabular-nums">{passkey.synced && "Synced · "}{passkey.last_used_at ? <>Last used <time dateTime={passkey.last_used_at} title={formatDateTime(passkey.last_used_at)}>{formatRelative(passkey.last_used_at)}</time></> : <>Added <time dateTime={passkey.created_at} title={formatDateTime(passkey.created_at)}>{formatRelative(passkey.created_at)}</time>, not used yet</>}</div>
                  {passkey.blocked && <div className="text-xs text-destructive">It reported fewer uses than before, which can mean it was copied, so it no longer signs in. Remove it and add it again.</div>}
                </div>
                <Button variant="ghost" size="sm" onClick={() => { setDone(""); setRemoveProblem(undefined); setTarget(passkey); }} data-testid="remove-passkey">
                  Remove<span className="sr-only"> the passkey {passkey.name}</span>
                </Button>
              </li>)}
            </ul>}
            {removeProblem && <ProblemAlert problem={removeProblem} testId="passkey-remove-problem" />}
          </>}>
          <Button variant="outline" onClick={() => openDialog("passkey")} disabled={!passkeys.canAdd} focusableWhenDisabled data-testid="open-add-passkey">Add a passkey</Button>
        </SettingRow>
        <SettingRow testId="method-password" title="Password" state="Used with a 6-digit code">
          <Button variant="outline" onClick={() => openDialog("password")} data-testid="open-change-password">Change</Button>
        </SettingRow>
        <SettingRow testId="method-authenticator" title="Authenticator app" state="Gives the 6-digit code">
          <Button variant="outline" onClick={() => openDialog("authenticator")} data-testid="open-new-authenticator">Move to a new phone</Button>
        </SettingRow>
      </>}
      {(sessionsMode === "admin" || sessionsMode === "view-as") && <SessionsLine mode={sessionsMode} customer={session.view_as} />}
    </SettingRows>
    {own && customer && !session.person && shell.viewer.can(peopleRoute) && <PeopleSection session={session} className={section} />}
    {session.reseller && shell.viewer.can("GET /api/v1/brand/mine") && <BrandSettings owner="mine" />}
    {(sessionsMode === "customer" || sessionsMode === "customer-without-list") && <OwnSessions listed={sessionsMode === "customer"} />}
    {listed && <section className={section} aria-labelledby="account-websites">
      <h2 id="account-websites">Your websites</h2>
      {sitesProblem && <ProblemAlert problem={sitesProblem} onRetry={websites.retry} testId="account-websites-problem" />}
      {!sites && !sitesProblem && <div aria-busy="true"><span className="sr-only">Loading your websites…</span><Skeleton className="h-10 w-full" /></div>}
      {sites && (sites.length === 0
        ? <div className="text-sm text-muted-foreground">No websites yet. Ask your host to add yours.</div>
        : <ul role="list" className="flex flex-col gap-2" data-testid="account-websites-list">
          {sites.map((site) => <li key={site.account_id}>
            <Link to="/websites/sites/$accountId" params={{ accountId: site.account_id }} className="text-sm font-medium text-primary underline-offset-4 wrap-anywhere hover:underline">
              <span translate="no">{site.domain}</span>
            </Link>
          </li>)}
        </ul>)}
    </section>}

    {own && session.username && <Dialog open={open} disablePointerDismissal onOpenChange={(next) => { if (!next) setOpen(false); }} onOpenChangeComplete={(next) => { if (!next) setDialog(undefined); }}>
      <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="account-dialog">
        {dialog === "passkey" && <AddPasskeyForm key={round} username={session.username} csrf={session.csrf_token} onCancel={() => setOpen(false)}
          onAdded={(added) => { void passkeys.reload(); finished(`Added the passkey ${added}. Next time, choose Sign in with a passkey.`); }} />}
        {dialog === "password" && <PasswordForm key={round} username={session.username} csrf={session.csrf_token} onCancel={() => setOpen(false)} onChanged={finished} />}
        {dialog === "authenticator" && <AuthenticatorForm key={round} username={session.username} csrf={session.csrf_token} onCancel={() => setOpen(false)} onChanged={finished} />}
      </DialogContent>
    </Dialog>}
    <Dialog open={Boolean(target)} onOpenChange={(next) => { if (!next && !removing) setTarget(undefined); }}>
      <DialogContent showCloseButton={false} data-testid="remove-passkey-dialog">
        {target && <>
          <DialogHeader>
            <DialogTitle className="leading-snug wrap-anywhere">Remove the passkey {target.name}?</DialogTitle>
            <DialogDescription className="text-start">It stops signing in at once. Your password and code keep working.</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button type="button" variant="outline" autoFocus disabled={removing} onClick={() => setTarget(undefined)} data-testid="cancel-remove-passkey">Keep it</Button>
            <Button type="button" variant="destructive" disabled={removing} onClick={() => void remove()} data-testid="confirm-remove-passkey">{removing && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{removing ? "Removing…" : "Remove passkey"}</Button>
          </DialogFooter>
        </>}
      </DialogContent>
    </Dialog>
  </div>;
}
