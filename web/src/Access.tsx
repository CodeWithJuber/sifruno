import { useCallback, useEffect, useRef, useState } from "react";
import { CircleCheck, LoaderCircle, LockKeyhole, LogOut, RefreshCw, ShieldCheck } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { dateLabel } from "@/lib/api";
import type { Resource } from "@/lib/api";
import { SiteApiError } from "@/lib/sites-api";
import type { OperatorSession } from "@/lib/sites-api";
import { accessError, getAccessInventory, getAccessSession, loginAccessSession, logoutAccessSession, revokeAccessSession, revokeOtherAccessSessions } from "@/lib/access-api";
import type { AccessInventory, AccessSession } from "@/lib/access-api";

// The base styles colour <p> outside Tailwind's layers, so coloured text
// uses div or span, as on the other new screens.
const panel = "rounded-lg border border-border bg-card";

type Pending = { kind: "one"; session: AccessSession } | { kind: "others"; count: number };

export default function Access({ revision, onStatus }: { revision: number; onStatus: (value: Resource<unknown>) => void }) {
  const [session, setSession] = useState<OperatorSession>();
  const [inventory, setInventory] = useState<AccessInventory>();
  const [fresh, setFresh] = useState(false);
  const [accessKey, setAccessKey] = useState("");
  const [pending, setPending] = useState<Pending>();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [attempt, setAttempt] = useState(0);
  const epoch = useRef(0);
  const actionPending = useRef(false);
  const mounted = useRef(false);
  // The confirmation's safe action, focused when it opens; and where focus
  // goes once a sign-out worked and the row that opened it is gone.
  const keepButton = useRef<HTMLButtonElement>(null);
  const sessionsHeading = useRef<HTMLHeadingElement>(null);
  const afterRevoke = useRef<HTMLElement | null>(null);
  const authenticated = session?.authenticated === true;
  const others = inventory?.items.filter((item) => !item.current) ?? [];
  const canChange = authenticated && fresh && !busy;

  const clearPrivate = useCallback(() => { setInventory(undefined); setFresh(false); setPending(undefined); setAccessKey(""); }, []);
  const fail = useCallback((failure: unknown) => {
    setError(accessError(failure)); setFresh(false); setPending(undefined);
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
    setBusy("Checking local sessions"); setFresh(false); setError(undefined); setPending(undefined);
    void (async () => {
      try {
        const next = await getAccessSession();
        if (!isLive()) return;
        setSession(next);
        if (next.authenticated) await loadInventory(isLive);
        else clearPrivate();
        if (isLive()) setLoadedAt(new Date());
      } catch (failure) { if (isLive()) fail(failure); }
      finally { if (isLive()) setBusy(undefined); }
    })();
    return () => { if (generation === epoch.current) ++epoch.current; };
  }, [revision, attempt, loadInventory, clearPrivate, fail]);
  useEffect(() => { onStatus({ data: session, loading: Boolean(busy), error, loadedAt }); }, [session, busy, error, loadedAt, onStatus]);
  useEffect(() => {
    if (!session?.authenticated) return;
    const timer = setTimeout(() => {
      ++epoch.current; setSession({ authenticated: false }); clearPrivate(); setBusy(undefined); setNotice(undefined);
      setError("Your session ended. Sign in again to see who is signed in.");
    }, Math.max(0, Date.parse(session.expires_at) - Date.now()));
    return () => clearTimeout(timer);
  }, [session, clearPrivate]);

  async function run(label: string, action: (isLive: () => boolean) => Promise<void>) {
    if (!mounted.current || actionPending.current || busy) return;
    actionPending.current = true;
    const generation = epoch.current;
    const isLive = () => mounted.current && generation === epoch.current;
    setBusy(label); setError(undefined); setNotice(undefined);
    try { await action(isLive); }
    catch (failure) { if (isLive()) fail(failure); }
    finally {
      actionPending.current = false;
      if (isLive()) setBusy(undefined);
      else if (mounted.current) setAttempt((value) => value + 1);
    }
  }
  const refresh = () => { if (busy || actionPending.current) return; setPending(undefined); setNotice(undefined); setAttempt((value) => value + 1); };
  async function login(event: React.FormEvent) {
    event.preventDefault();
    if (busy || actionPending.current || !accessKey.trim()) return;
    const key = accessKey; setAccessKey("");
    await run("Signing in", async (isLive) => {
      const next = await loginAccessSession(key);
      if (!isLive()) return;
      if (!next.authenticated) throw new SiteApiError(401, "unauthorized", "Sign-in was not accepted.");
      setSession(next); await loadInventory(isLive);
    });
  }
  async function signOut() {
    if (!session?.authenticated) return;
    const csrf = session.csrf_token;
    await run("Signing out", async (isLive) => {
      const next = await logoutAccessSession(csrf);
      if (!isLive()) return;
      if (next.authenticated) throw new SiteApiError(0, "invalid_response", "Sign-out was not confirmed.");
      ++epoch.current; setSession(next); clearPrivate(); setBusy(undefined); setLoadedAt(new Date()); setNotice("Signed out.");
    });
  }
  async function confirmRevocation() {
    if (!pending || !session?.authenticated || !canChange) return;
    const target = pending, csrf = session.csrf_token;
    if (target.kind === "one" && (!inventory?.items.some((item) => item.id === target.session.id && !item.current) || target.session.current)) { setPending(undefined); return; }
    await run("Signing out other sessions", async (isLive) => {
      const result = target.kind === "one" ? await revokeAccessSession(target.session.id, csrf) : await revokeOtherAccessSessions(csrf);
      if (!isLive()) return;
      afterRevoke.current = sessionsHeading.current;
      setPending(undefined); setInventory(undefined); setFresh(false);
      setNotice(result.revoked_count === 0 ? "No other sessions were left to sign out." : `Signed out ${result.revoked_count} ${result.revoked_count === 1 ? "other session" : "other sessions"}. This one stays signed in.`);
      await loadInventory(isLive);
    });
  }

  return <div className="@container flex w-full max-w-[70rem] min-w-0 flex-col gap-4" data-testid="access-page" aria-busy={Boolean(busy)}>
    <div className="flex items-center gap-2 text-sm text-muted-foreground"><ShieldCheck className="size-4 shrink-0 text-primary" aria-hidden="true" />The sessions signed in to this panel. Sign out any you do not recognise.</div>
    {error && <ProblemAlert problem={{ what: "The signed-in sessions could not be shown", why: error, next: "Refresh the list. If your session ended, sign in again first.", technical: "", status: 0 }} onRetry={busy ? undefined : refresh} testId="access-problem" />}
    {notice && <Alert variant="success" role="status"><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{notice}</AlertTitle></Alert>}
    {!session ? <section className={`${panel} max-w-xl p-4 md:p-6`} aria-label="Your session">
      <div role="status" className="text-sm text-foreground">{busy ? "Checking your session…" : "Your session could not be checked. The panel may have restarted; try again in a moment."}</div>
      {!busy && <Button variant="outline" className="mt-3" onClick={refresh}><RefreshCw aria-hidden="true" />Try again</Button>}
    </section> : !authenticated ? <section className={`${panel} max-w-xl p-4 md:p-6`} aria-labelledby="access-sign-in-heading">
      <div className="flex items-start gap-3">
        <LockKeyhole className="size-5 shrink-0 translate-y-1 text-primary" aria-hidden="true" />
        <div className="min-w-0"><h2 id="access-sign-in-heading">Sign in with the access key</h2><div className="mt-1 text-sm text-muted-foreground wrap-anywhere">Show it on the server with <code className="wrap-anywhere">sudo cat /var/lib/sifpanel/state/operator/access.key</code>.</div></div>
      </div>
      <form onSubmit={login} autoComplete="off" data-testid="access-login" className="mt-6 flex flex-col items-start gap-6">
        <Field className="max-w-sm">
          <FieldLabel htmlFor="access-key">Access key</FieldLabel>
          <Input id="access-key" type="password" autoComplete="off" spellCheck={false} value={accessKey} onChange={(event) => setAccessKey(event.target.value)} disabled={Boolean(busy)} required aria-describedby="access-key-hint" />
          <FieldDescription id="access-key-hint">The key is cleared when you submit. It is never saved in browser storage.</FieldDescription>
        </Field>
        <Button type="submit" disabled={Boolean(busy) || !accessKey.trim()}>{busy === "Signing in" && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}Sign in</Button>
      </form>
    </section> : <>
      <section className={`${panel} p-4 md:p-6`} aria-labelledby="access-current-heading">
        <div className="flex flex-wrap items-center gap-3">
          <div className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-secondary text-primary"><LockKeyhole className="size-5" aria-hidden="true" /></div>
          <div className="min-w-0 flex-1 basis-48">
            <h2 id="access-current-heading" className="flex flex-wrap items-center gap-2">This browser <Badge variant="secondary">Current session</Badge></h2>
            <div className="mt-1 text-sm text-muted-foreground wrap-anywhere">Expires <time dateTime={session.authenticated ? session.expires_at : undefined}>{session.authenticated ? dateLabel(session.expires_at) : ""}</time></div>
          </div>
          <Button variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => void signOut()} data-testid="access-signout"><LogOut aria-hidden="true" />Sign out</Button>
        </div>
        <div className="mt-4 text-xs text-muted-foreground">Sign out ends this session. Signing out other sessions keeps this one.</div>
      </section>
      <section className={`${panel} min-w-0`} aria-labelledby="access-sessions-heading">
        <div className="flex flex-wrap items-start justify-between gap-3 p-4">
          <div className="min-w-0"><h2 id="access-sessions-heading" ref={sessionsHeading} tabIndex={-1} className="outline-none">Signed-in sessions</h2><div className="mt-1 text-sm text-muted-foreground">{inventory ? `${inventory.items.length} of ${inventory.capacity} sessions · each ends after ${inventory.idle_seconds / 60} minutes unused, or ${inventory.kept_idle_seconds / 3600} hours if kept signed in` : "Check the sessions currently signed in to this server."}</div></div>
          <Button variant="ghost" size="sm" disabled={Boolean(busy)} onClick={refresh} data-testid="access-refresh"><RefreshCw aria-hidden="true" />Refresh sessions</Button>
        </div>
        {!fresh && <div className="px-4 pb-3 text-sm text-muted-foreground" role="status">{busy ? "Refreshing the sessions…" : "Refresh the list before signing out other sessions."}</div>}
        {inventory && <ul className="m-0 list-none p-0" aria-label="Signed-in sessions">{inventory.items.map((item, index) => <li key={item.id} className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-3 border-t border-border p-4 @3xl:grid-cols-[minmax(11rem,1fr)_minmax(0,1.7fr)_6rem] @3xl:gap-4" data-testid={item.current ? "access-current-row" : "access-other-row"}>
          <div className="flex min-w-0 flex-wrap items-center gap-2 text-sm"><LockKeyhole className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" /><strong className="font-medium text-foreground">{item.current ? "This session" : `Other session ${inventory.items.slice(0, index + 1).filter((entry) => !entry.current).length}`}</strong>{item.current && <Badge variant="secondary">Current</Badge>}{item.kept_signed_in && <Badge variant="outline">Kept signed in</Badge>}</div>
          <dl className="col-span-2 row-start-2 grid min-w-0 grid-cols-2 gap-3 @3xl:col-span-1 @3xl:row-start-auto">
            <div className="flex min-w-0 flex-col gap-1"><dt className="text-xs text-muted-foreground">Created</dt><dd className="text-sm wrap-anywhere text-foreground"><time dateTime={item.created_at}>{dateLabel(item.created_at)}</time></dd></div>
            <div className="flex min-w-0 flex-col gap-1"><dt className="text-xs text-muted-foreground">Expires</dt><dd className="text-sm wrap-anywhere text-foreground"><time dateTime={item.expires_at}>{dateLabel(item.expires_at)}</time></dd></div>
          </dl>
          {!item.current && <Button variant="destructive" size="sm" className="justify-self-end" disabled={!canChange} onClick={() => { afterRevoke.current = null; setPending({ kind: "one", session: item }); }}>Sign out<span className="sr-only"> the session started {dateLabel(item.created_at)}</span></Button>}
        </li>)}</ul>}
        {fresh && inventory && others.length === 0 && <Empty className="p-6"><EmptyHeader><EmptyMedia variant="icon"><ShieldCheck aria-hidden="true" /></EmptyMedia><EmptyTitle>No other sessions are signed in.</EmptyTitle><EmptyDescription>Only this browser is signed in.</EmptyDescription></EmptyHeader></Empty>}
        <div className="mt-4 flex flex-wrap items-center justify-between gap-3 border-t border-border p-4">
          <div className="max-w-md text-xs text-muted-foreground">The panel does not record devices or places, so a session is known by when it started.</div>
          <Button variant="destructive" size="sm" disabled={!canChange || others.length === 0} onClick={() => { afterRevoke.current = null; setPending({ kind: "others", count: others.length }); }} data-testid="access-revoke-others">Sign out all other sessions</Button>
        </div>
      </section>
    </>}
    {busy && session && <div className="text-xs text-muted-foreground" role="status">{busy}…</div>}
    {/* The confirmation names what goes; its safe action has focus. A closed
        dialog keeps its last text while it fades out. */}
    <Dialog open={Boolean(pending && authenticated)} onOpenChange={(open) => { if (!open && !busy) setPending(undefined); }}>
      <DialogContent showCloseButton={false} data-testid="access-confirm" initialFocus={keepButton} finalFocus={() => afterRevoke.current ?? true}>
        {pending && <>
          <DialogHeader>
            <DialogTitle>{pending.kind === "one" ? "Sign out this other session?" : "Sign out all other sessions?"}</DialogTitle>
            <DialogDescription className="text-foreground">{pending.kind === "one" ? <>End the session started <strong className="font-semibold">{dateLabel(pending.session.created_at)}</strong>. Whoever uses it must sign in again.</> : <>End every other session on this panel: <strong className="font-semibold">{pending.count}</strong> {pending.count === 1 ? "other session" : "other sessions"} when the list was last read. Whoever uses them must sign in again.</>}</DialogDescription>
          </DialogHeader>
          <div className="text-sm text-muted-foreground">This browser stays signed in.</div>
          <DialogFooter>
            <Button ref={keepButton} variant="outline" disabled={Boolean(busy)} onClick={() => setPending(undefined)}>Keep {pending.kind === "one" ? "it" : "them"} signed in</Button>
            <Button variant="destructive" disabled={!canChange} onClick={() => void confirmRevocation()} data-testid="access-confirm-revoke">{busy === "Signing out other sessions" && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}{pending.kind === "one" ? "Sign it out" : "Sign them out"}</Button>
          </DialogFooter>
        </>}
      </DialogContent>
    </Dialog>
  </div>;
}
