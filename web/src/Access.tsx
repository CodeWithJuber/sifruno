import { useCallback, useEffect, useRef, useState } from "react";
import { CircleCheck, LoaderCircle, LockKeyhole, LogOut, RefreshCw } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { formatDateTime, formatDuration, formatRelative } from "@/lib/format";
import type { Resource } from "@/lib/api";
import { otherAdmins, sessionNames } from "@/lib/people";
import { SiteApiError } from "@/lib/sites-api";
import type { OperatorSession } from "@/lib/sites-api";
import { getAccessInventory, getAccessSession, loginAccessSession, logoutAccessSession, revokeAccessSession, revokeOtherAccessSessions } from "@/lib/access-api";
import type { AccessInventory, AccessSession } from "@/lib/access-api";

// Security: the sessions signed in to this panel, in one list. This
// browser is its first row; every other session is named by when it signed
// in, and can be signed out here, one at a time or all at once. The base
// styles colour <p> outside Tailwind's layers, so coloured text uses div or
// span, as on the other new screens.

const panel = "rounded-lg border border-border bg-card";

type Pending = { kind: "one"; session: AccessSession; name: string } | { kind: "others"; count: number };

// What went wrong, in the panel's three parts, by what the server said.
function sessionProblem(failure: unknown, what: string): Problem {
  const technical = failure instanceof SiteApiError ? `${failure.code}${failure.status ? ` · status ${failure.status}` : ""}` : failure instanceof Error ? failure.name : "unknown error";
  const status = failure instanceof SiteApiError ? failure.status : 0;
  const why = failure instanceof SiteApiError ? failure.message : "The panel could not read the answer.";
  const next = status === 401 ? "Sign in again."
    : status === 404 ? "That session has already ended. The list is read again."
      : status === 429 ? "Wait a minute, then try again."
        : status === 0 ? "Check that this computer is online, then try again."
          : "Refresh the list, then try again.";
  return { what, why, next, technical, status };
}

// ---- Behaviour --------------------------------------------------------------

// The Security page's state and verbs: this browser's session, the list of
// sessions (fresh or not), what is running, and the last notice or problem.
// A request answered after the page moved on is ignored (epoch).
function useSessions(revision: number, onStatus: (value: Resource<unknown>) => void) {
  const [session, setSession] = useState<OperatorSession>();
  const [inventory, setInventory] = useState<AccessInventory>();
  const [fresh, setFresh] = useState(false);
  const [busy, setBusy] = useState<string>();
  const [problem, setProblem] = useState<Problem>();
  const [keyError, setKeyError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [attempt, setAttempt] = useState(0);
  const epoch = useRef(0);
  const actionPending = useRef(false);
  const mounted = useRef(false);
  const authenticated = session?.authenticated === true;

  const clearPrivate = useCallback(() => { setInventory(undefined); setFresh(false); }, []);
  const fail = useCallback((failure: unknown, what: string) => {
    setProblem(sessionProblem(failure, what)); setFresh(false);
    if (failure instanceof SiteApiError && failure.status === 401) { setSession({ authenticated: false }); clearPrivate(); setNotice(undefined); }
  }, [clearPrivate]);
  const loadInventory = useCallback(async (isLive: () => boolean) => {
    const next = await getAccessInventory();
    if (!isLive()) return;
    setInventory(next); setFresh(true); setLoadedAt(new Date());
  }, []);

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; ++epoch.current; };
  }, []);
  useEffect(() => {
    if (actionPending.current) return;
    const generation = ++epoch.current;
    const isLive = () => mounted.current && generation === epoch.current;
    setBusy("Reading the sessions"); setFresh(false); setProblem(undefined);
    void (async () => {
      try {
        const next = await getAccessSession();
        if (!isLive()) return;
        setSession(next);
        if (next.authenticated) await loadInventory(isLive);
        else clearPrivate();
        if (isLive()) setLoadedAt(new Date());
      } catch (failure) { if (isLive()) fail(failure, "The sessions could not be shown."); }
      finally { if (isLive()) setBusy(undefined); }
    })();
    return () => { if (generation === epoch.current) ++epoch.current; };
  }, [revision, attempt, loadInventory, clearPrivate, fail]);
  useEffect(() => { onStatus({ data: session, loading: Boolean(busy), error: problem?.what, loadedAt }); }, [session, busy, problem, loadedAt, onStatus]);
  useEffect(() => {
    if (!session?.authenticated) return;
    const timer = setTimeout(() => {
      ++epoch.current; setSession({ authenticated: false }); clearPrivate(); setBusy(undefined); setNotice(undefined);
      setProblem({ what: "Your session ended.", why: "Sessions end after a while, or when signed out elsewhere.", next: "Sign in again to see who is signed in.", technical: "", status: 401 });
    }, Math.max(0, Date.parse(session.expires_at) - Date.now()));
    return () => clearTimeout(timer);
  }, [session, clearPrivate]);

  async function run(label: string, what: string, action: (isLive: () => boolean) => Promise<void>) {
    if (!mounted.current || actionPending.current || busy) return;
    actionPending.current = true;
    const generation = epoch.current;
    const isLive = () => mounted.current && generation === epoch.current;
    setBusy(label); setProblem(undefined); setNotice(undefined);
    try { await action(isLive); }
    catch (failure) { if (isLive()) fail(failure, what); }
    finally {
      actionPending.current = false;
      if (isLive()) setBusy(undefined);
      else if (mounted.current) setAttempt((value) => value + 1);
    }
  }
  const refresh = () => { if (busy || actionPending.current) return; setNotice(undefined); setAttempt((value) => value + 1); };
  // Signing in with the access key: an empty key or a refused one is the
  // field's problem, shown at the field.
  async function signIn(key: string): Promise<boolean> {
    if (!key.trim()) { setKeyError("Enter the access key."); return false; }
    setKeyError(undefined);
    let ok = false;
    await run("Signing in", "You were not signed in.", async (isLive) => {
      try {
        const next = await loginAccessSession(key);
        if (!isLive()) return;
        if (!next.authenticated) { setKeyError("The access key was not accepted. Check it and try again."); return; }
        setSession(next); await loadInventory(isLive); ok = true;
      } catch (failure) {
        if (failure instanceof SiteApiError && (failure.status === 401 || failure.status === 403)) { setKeyError("The access key was not accepted. Check it and try again."); return; }
        throw failure;
      }
    });
    return ok;
  }
  async function signOut() {
    if (!session?.authenticated) return;
    const csrf = session.csrf_token;
    await run("Signing out", "You were not signed out.", async (isLive) => {
      const next = await logoutAccessSession(csrf);
      if (!isLive()) return;
      if (next.authenticated) throw new SiteApiError(0, "invalid_response", "The panel did not confirm the sign-out.");
      ++epoch.current; setSession(next); clearPrivate(); setBusy(undefined); setLoadedAt(new Date()); setNotice("Signed out.");
    });
  }
  async function end(target: Pending): Promise<boolean> {
    if (!session?.authenticated || !fresh || busy) return false;
    const csrf = session.csrf_token;
    if (target.kind === "one" && !inventory?.items.some((item) => item.id === target.session.id && !item.current)) return false;
    let ok = false;
    await run("Signing out other sessions", target.kind === "one" ? "That session was not signed out." : "The other sessions were not signed out.", async (isLive) => {
      const result = target.kind === "one" ? await revokeAccessSession(target.session.id, csrf) : await revokeOtherAccessSessions(csrf);
      if (!isLive()) return;
      setInventory(undefined); setFresh(false);
      setNotice(result.revoked_count === 0 ? "No other sessions were left to sign out." : target.kind === "one" ? `Signed out the session ${target.name.replace(/^Signed in /, "from ")}.` : `Signed out ${result.revoked_count} ${result.revoked_count === 1 ? "other session" : "other sessions"}. This browser stays signed in.`);
      ok = true;
      await loadInventory(isLive);
    });
    return ok;
  }
  return { session, authenticated, inventory, fresh, busy, problem, keyError, notice, refresh, signIn, signOut, end };
}

// ---- Pieces -----------------------------------------------------------------

function SignInForm({ busy, error, onSignIn }: { busy: boolean; error?: string; onSignIn: (key: string) => Promise<boolean> }) {
  const [key, setKey] = useState("");
  const field = useRef<HTMLInputElement>(null);
  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const value = key; setKey("");
    if (!(await onSignIn(value))) field.current?.focus();
  };
  return <section className={`${panel} max-w-xl p-4 md:p-6`} aria-labelledby="access-sign-in-heading">
    <div className="flex items-start gap-3">
      <LockKeyhole className="size-5 shrink-0 translate-y-1 text-primary" aria-hidden="true" />
      <div className="min-w-0"><h2 id="access-sign-in-heading">Sign in with the access key</h2><div className="mt-1 text-sm text-muted-foreground wrap-anywhere">On the server: <code translate="no" className="wrap-anywhere">sudo cat /var/lib/sifpanel/state/operator/access.key</code></div></div>
    </div>
    <form onSubmit={(event) => void submit(event)} noValidate data-testid="access-login" className="mt-6 flex flex-col items-start gap-4">
      <Field className="max-w-sm" data-invalid={error ? true : undefined}>
        <FieldLabel htmlFor="access-key">Access key</FieldLabel>
        <Input id="access-key" ref={field} name="access-key" type="password" autoComplete="current-password" spellCheck={false} translate="no" value={key} onChange={(event) => setKey(event.target.value)} disabled={busy} required
          aria-invalid={error ? true : undefined} aria-describedby={error ? "access-key-hint access-key-error" : "access-key-hint"} />
        <FieldDescription id="access-key-hint">Cleared when you sign in; never kept in this browser.</FieldDescription>
        {error && <FieldError id="access-key-error">{error}</FieldError>}
      </Field>
      <Button type="submit" disabled={busy}>{busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Signing in…" : "Sign in"}</Button>
    </form>
  </section>;
}

// One row per session: its name, when it ends, and its action. A table
// from a wide container down; on a phone each row stacks.
function SessionTable({ inventory, names, canChange, busy, onSignOut, onEnd }: {
  inventory: AccessInventory; names: Map<string, string>; canChange: boolean; busy: boolean;
  onSignOut: () => void; onEnd: (session: AccessSession, name: string) => void;
}) {
  return <div className="@container">
    <table className="w-full text-sm @max-lg:block" aria-labelledby="access-sessions-heading">
      <thead className="@max-lg:hidden">
        <tr className="border-b border-border text-xs text-muted-foreground">
          <th scope="col" className="h-10 px-3 text-start font-medium">Session</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Ends</th>
          <th scope="col" className="h-10 px-3 text-end font-medium"><span className="sr-only">Action</span></th>
        </tr>
      </thead>
      <tbody className="@max-lg:flex @max-lg:flex-col @max-lg:gap-2">
        {/* This browser first, then the newest. */}
        {[...inventory.items].sort((a, b) => Number(b.current) - Number(a.current) || Date.parse(b.created_at) - Date.parse(a.created_at)).map((item) => {
          const name = names.get(item.id) ?? "Session";
          return <tr key={item.id} className="border-b border-border last:border-0 @max-lg:grid @max-lg:grid-cols-[minmax(0,1fr)_auto] @max-lg:items-center @max-lg:gap-x-3 @max-lg:gap-y-1 @max-lg:rounded-lg @max-lg:border @max-lg:p-3 @max-lg:last:border" data-testid={item.current ? "access-current-row" : "access-other-row"}>
            <th scope="row" className="px-3 py-2 text-start font-medium @max-lg:p-0">
              <span className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="text-foreground tabular-nums">{name}</span>
                {item.username ? <bdi className="text-muted-foreground wrap-anywhere" translate="no" data-testid="access-username">{item.username}</bdi> : <span className="text-muted-foreground">access key</span>}
                {item.kept_signed_in && <Badge variant="outline">Kept signed in</Badge>}
              </span>
            </th>
            <td className="px-3 py-2 text-muted-foreground tabular-nums @max-lg:col-start-1 @max-lg:row-start-2 @max-lg:p-0"><span className="@lg:hidden">Ends </span><time dateTime={item.expires_at} title={formatDateTime(item.expires_at)}>{formatRelative(item.expires_at)}</time></td>
            <td className="px-3 py-2 text-end @max-lg:col-start-2 @max-lg:row-span-2 @max-lg:row-start-1 @max-lg:p-0">
              {item.current
                ? <Button variant="outline" size="sm" disabled={busy} onClick={onSignOut} data-testid="access-signout"><LogOut aria-hidden="true" data-icon="inline-start" />Sign out<span className="sr-only"> of this browser</span></Button>
                : <Button variant="destructive" size="sm" disabled={!canChange} onClick={() => onEnd(item, name)}>Sign out<span className="sr-only"> the session {name.replace(/^Signed in /, "signed in ")}</span></Button>}
            </td>
          </tr>;
        })}
      </tbody>
    </table>
  </div>;
}

// ---- The screen -------------------------------------------------------------

export default function Access({ revision, onStatus }: { revision: number; onStatus: (value: Resource<unknown>) => void }) {
  const model = useSessions(revision, onStatus);
  const { session, authenticated, inventory, fresh, busy, problem, notice } = model;
  const [pending, setPending] = useState<Pending>();
  // The confirmation's safe action, focused when it opens; and where focus
  // goes once a sign-out worked and the row that opened it is gone.
  const keepButton = useRef<HTMLButtonElement>(null);
  const sessionsHeading = useRef<HTMLHeadingElement>(null);
  const afterEnd = useRef<HTMLElement | null>(null);
  const others = inventory?.items.filter((item) => !item.current) ?? [];
  const canChange = authenticated && fresh && !busy;
  const alsoOut = otherAdmins(inventory?.items ?? []);
  const names = inventory ? sessionNames(inventory.items, (iso) => formatDateTime(iso)) : new Map<string, string>();
  const idle = inventory ? formatDuration(inventory.idle_seconds) : "";
  const keptIdle = inventory ? formatDuration(inventory.kept_idle_seconds) : "";
  const confirm = async () => {
    if (!pending) return;
    if (await model.end(pending)) { afterEnd.current = sessionsHeading.current; }
    setPending(undefined);
  };

  return <div className="@container flex w-full max-w-5xl min-w-0 flex-col gap-4" data-testid="access-page" aria-busy={Boolean(busy)}>
    {problem && <ProblemAlert problem={problem} onRetry={busy ? undefined : model.refresh} testId="access-problem" />}
    {notice && <Alert variant="success" role="status"><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{notice}</AlertTitle></Alert>}
    {!session ? <section className={`${panel} max-w-xl p-4 md:p-6`} aria-label="Your session">
      <div role="status" className="text-sm text-foreground">{busy ? "Checking your session…" : "Your session could not be checked."}</div>
      {!busy && <Button variant="outline" className="mt-3" onClick={model.refresh}><RefreshCw aria-hidden="true" data-icon="inline-start" />Try again</Button>}
    </section> : !authenticated ? <SignInForm busy={busy === "Signing in"} error={model.keyError} onSignIn={model.signIn} />
      : <section className={`${panel} flex min-w-0 flex-col gap-4 p-4 md:p-6`} aria-labelledby="access-sessions-heading">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 items-baseline gap-3">
            <h2 id="access-sessions-heading" ref={sessionsHeading} tabIndex={-1} className="outline-none">Signed-in sessions</h2>
            {inventory && <span className="text-sm text-muted-foreground tabular-nums" data-testid="access-count">{inventory.items.length} of {inventory.capacity}</span>}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="ghost" size="icon-sm" disabled={Boolean(busy)} onClick={model.refresh} data-testid="access-refresh"><RefreshCw aria-hidden="true" /><span className="sr-only">Refresh the sessions</span></Button>
            <Button variant="destructive" disabled={!canChange || others.length === 0} onClick={() => { afterEnd.current = null; setPending({ kind: "others", count: others.length }); }} data-testid="access-revoke-others">Sign out other sessions</Button>
          </div>
        </div>
        {!fresh && <div className="text-sm text-muted-foreground" role="status">{busy ? "Reading the sessions…" : "Refresh the list before signing out other sessions."}</div>}
        {inventory && <SessionTable inventory={inventory} names={names} canChange={canChange} busy={Boolean(busy)} onSignOut={() => void model.signOut()}
          onEnd={(item, name) => { afterEnd.current = null; setPending({ kind: "one", session: item, name }); }} />}
        {fresh && inventory && others.length === 0 && <div className="text-sm text-muted-foreground" data-testid="access-only-this">Only this browser is signed in.</div>}
        {inventory && <details className="text-sm">
          <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">How sessions end</summary>
          <div className="mt-2 text-muted-foreground">A session ends after {idle} unused ({keptIdle} when kept signed in), and at the latest at the time under Ends. The panel does not record devices or places, so a session is known by when it signed in.</div>
        </details>}
      </section>}
    {busy && session && <div className="sr-only" role="status">{busy}…</div>}
    {/* The confirmation names what goes; its safe action has focus. A closed
        dialog keeps its last text while it fades out. */}
    <Dialog open={Boolean(pending && authenticated)} onOpenChange={(open) => { if (!open && !busy) setPending(undefined); }}>
      <DialogContent showCloseButton={false} data-testid="access-confirm" initialFocus={keepButton} finalFocus={() => afterEnd.current ?? true}>
        {pending && <>
          <DialogHeader>
            <DialogTitle>{pending.kind === "one" ? "Sign out this session?" : `Sign out ${pending.count === 1 ? "1 other session" : `${pending.count} other sessions`}?`}</DialogTitle>
            <DialogDescription className="text-foreground">{pending.kind === "one" ? <><strong className="font-semibold tabular-nums">{pending.name}</strong>{pending.session.username && <> (<bdi translate="no">{pending.session.username}</bdi>)</>} must sign in again. This browser stays signed in.</> : <>Whoever uses them must sign in again{alsoOut.length > 0 && <>, also the other admins: <bdi className="wrap-anywhere" translate="no">{alsoOut.join(", ")}</bdi></>}. This browser stays signed in.</>}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button ref={keepButton} variant="outline" disabled={Boolean(busy)} onClick={() => setPending(undefined)}>Keep {pending.kind === "one" ? "it" : "them"} signed in</Button>
            <Button variant="destructive" disabled={!canChange} onClick={() => void confirm()} data-testid="access-confirm-revoke">{busy === "Signing out other sessions" && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{pending.kind === "one" ? "Sign it out" : "Sign them out"}</Button>
          </DialogFooter>
        </>}
      </DialogContent>
    </Dialog>
  </div>;
}
