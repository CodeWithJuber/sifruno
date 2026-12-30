import { useEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { CircleCheck, LoaderCircle } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { SettingRow } from "@/components/setting-row";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { getOwnInventory, revokeAccessSession, revokeOtherAccessSessions } from "@/lib/access-api";
import type { OwnInventory } from "@/lib/access-api";
import { formatDateTime } from "@/lib/format";
import { confirmWords, idleWords, ownSessionRows, ownSessionsProblem, signedOutNotice } from "@/lib/own-sessions";
import type { OwnSessionRow, OwnSessionsMode } from "@/lib/own-sessions";
import { useShell } from "@/shell/context";
import { useHostName } from "@/websites/state";

// "Where you are signed in" on the Account page. A customer sees the
// browsers its login is signed in on and signs any other out, one at a time
// or all at once, as cPanel's users can; the server answers a customer's
// own session with its own login's sessions only. An admin's sessions are
// on Security, so an admin reads one line pointing there; an admin viewing
// as a customer reads that the sessions are the customer's own, and the
// page sends no request for them. The rules and words are in
// lib/own-sessions.ts. The base styles colour <p> outside Tailwind's
// layers, so coloured text uses div or span, as on the other new screens.

const section = "flex flex-col gap-4 rounded-lg border border-border bg-card p-4 md:p-6";

type Pending = { kind: "one"; row: OwnSessionRow } | { kind: "others"; count: number };

// The row for an admin (its sessions are on Security) and for an admin
// viewing as a customer (the customer's sessions are its own).
export function SessionsLine({ mode, customer }: { mode: Extract<OwnSessionsMode, "admin" | "view-as">; customer?: string }) {
  if (mode === "view-as") return <SettingRow title="Where you are signed in" testId="account-sessions-view-as" state={<>Not shown here: the sessions of <bdi translate="no">{customer}</bdi> are the customer&apos;s own.</>} />;
  return <SettingRow title="Where you are signed in" testId="account-sessions-admin" state="See your sessions and sign out other browsers.">
    <Link to="/security" className={buttonVariants({ variant: "outline" })} data-testid="account-sessions-security">Open Security</Link>
  </SettingRow>;
}

// The customer's section. listed is false when this panel's customer table
// does not let the login read the list: then the section says how to sign
// out everywhere else without it, and sends nothing.
export function OwnSessions({ listed }: { listed: boolean }) {
  const shell = useShell();
  const csrf = shell.viewer.session?.csrf_token ?? "";
  const hostName = useHostName();
  const hostRef = useRef(hostName);
  hostRef.current = hostName;
  const [inventory, setInventory] = useState<OwnInventory>();
  const [loadProblem, setLoadProblem] = useState<Problem>();
  const [actionProblem, setActionProblem] = useState<Problem>();
  const [loading, setLoading] = useState(listed);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [pending, setPending] = useState<Pending>();
  const [attempt, setAttempt] = useState(0);
  const heading = useRef<HTMLHeadingElement>(null);
  const keepButton = useRef<HTMLButtonElement>(null);
  // Where focus goes once a sign-out is done and its row is gone.
  const afterEnd = useRef<HTMLElement | null>(null);

  useEffect(() => {
    if (!listed) return;
    let live = true;
    setLoading(true);
    getOwnInventory().then(
      (next) => { if (live) { setInventory(next); setLoadProblem(undefined); } },
      (error: unknown) => { if (live) { setInventory(undefined); setLoadProblem(ownSessionsProblem(error, "Your sessions could not be shown", hostRef.current)); } },
    ).finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [listed, shell.revision, attempt]);

  if (!listed) return <section className={section} aria-labelledby="own-sessions-heading" data-testid="own-sessions-unlisted">
    <h2 id="own-sessions-heading">Where you are signed in</h2>
    <div className="text-sm text-muted-foreground">This panel does not list where you are signed in. Changing your password signs out every other browser.</div>
  </section>;

  const rows = inventory ? ownSessionRows(inventory, (iso) => formatDateTime(iso)) : [];
  const others = rows.filter((row) => !row.current);
  const ready = Boolean(inventory) && !loading && !busy && Boolean(csrf);
  const words = pending ? confirmWords(pending.kind, pending.kind === "one" ? 1 : pending.count, pending.kind === "one" ? pending.row.name : "") : undefined;
  const ask = (next: Pending) => { afterEnd.current = null; setNotice(""); setActionProblem(undefined); setPending(next); };
  const end = async () => {
    if (!pending || busy) return;
    const target = pending;
    setBusy(true); setActionProblem(undefined); setNotice("");
    try {
      const result = target.kind === "one" ? await revokeAccessSession(target.row.id, csrf) : await revokeOtherAccessSessions(csrf);
      setNotice(signedOutNotice(target.kind, result.revoked_count, target.kind === "one" ? target.row.name : ""));
    } catch (error) {
      setActionProblem(ownSessionsProblem(error, target.kind === "one" ? "That session was not signed out" : "Your other sessions were not signed out", hostRef.current));
    } finally {
      // The row may be gone either way: read the list again, and put focus
      // on the section's heading rather than on nothing.
      afterEnd.current = heading.current;
      setBusy(false); setPending(undefined); setAttempt((value) => value + 1);
    }
  };

  return <section className={section} aria-labelledby="own-sessions-heading" aria-busy={loading || busy} data-testid="own-sessions">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <h2 id="own-sessions-heading" ref={heading} tabIndex={-1} className="outline-none">Where you are signed in</h2>
      {others.length > 0 && <Button variant="outline" disabled={!ready} focusableWhenDisabled onClick={() => ask({ kind: "others", count: others.length })} data-testid="own-sessions-revoke-others">
        Sign out everywhere else
      </Button>}
    </div>
    {others.length > 0 && <div className="text-sm text-muted-foreground">Sign out any you no longer use or do not know.</div>}
    {/* Always in the page, so a sign-out's outcome is announced. */}
    <div role="status" data-testid="own-sessions-notice">{notice && <Alert variant="success" role={undefined}><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{notice}</AlertTitle></Alert>}</div>
    {actionProblem && <ProblemAlert problem={actionProblem} testId="own-sessions-action-problem" />}
    {loadProblem && <ProblemAlert problem={loadProblem} onRetry={() => setAttempt((value) => value + 1)} retrying={loading} testId="own-sessions-problem" />}
    {!inventory && !loadProblem && <div aria-busy="true"><span className="sr-only">Reading where you are signed in…</span><Skeleton className="h-14 w-full" /></div>}
    {inventory && <ul role="list" className="divide-y divide-border border-y border-border" data-testid="own-sessions-list">
      {rows.map((row) => <li key={row.id} className="flex items-center justify-between gap-3 py-2" data-testid="own-session-row" data-current={row.current ? "true" : undefined} data-kept={row.kept ? "true" : undefined}>
        <div className="flex min-w-0 flex-col gap-1">
          <span className="text-sm font-medium text-foreground tabular-nums wrap-anywhere" data-testid="own-session-name">{row.name}</span>
          <div className="text-xs text-muted-foreground tabular-nums" data-testid="own-session-meta">
            {row.current && <>Signed in <time dateTime={row.started} title={formatDateTime(row.started)}>{formatDateTime(row.started, "auto")}</time>. </>}
            {row.kept && "Kept signed in. "}
            Ends by <time dateTime={row.endsBy} title={formatDateTime(row.endsBy)}>{formatDateTime(row.endsBy, "auto")}</time>, or after {row.idle} unused.
          </div>
        </div>
        {!row.current && <Button variant="ghost" size="sm" disabled={!ready} focusableWhenDisabled onClick={() => ask({ kind: "one", row })} data-testid="own-session-signout">
          Sign out<span className="sr-only"> the session {row.name.replace(/^Signed in /, "signed in ")}</span>
        </Button>}
      </li>)}
    </ul>}
    {inventory && others.length === 0 && <div className="text-sm text-muted-foreground" data-testid="own-sessions-only-this">Only this browser is signed in.</div>}
    {inventory && <Disclosure label="How sessions end">
      <div>A session ends after {idleWords(inventory.idle_seconds)} unused, or {idleWords(inventory.kept_idle_seconds)} when kept signed in, and at the latest at the time shown. Your login can be signed in on {inventory.capacity} browsers at once; signing in on another signs out the oldest. The panel does not record devices or places, so a session is known by when it signed in.</div>
    </Disclosure>}
    {/* The confirmation names what goes; its safe action has focus. */}
    <Dialog open={Boolean(pending)} onOpenChange={(open) => { if (!open && !busy) setPending(undefined); }}>
      <DialogContent showCloseButton={false} data-testid="own-sessions-confirm" initialFocus={keepButton} finalFocus={() => afterEnd.current ?? true}>
        {words && <>
          <DialogHeader>
            <DialogTitle>{words.title}</DialogTitle>
            <DialogDescription className="text-start text-foreground">{words.body}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button ref={keepButton} variant="outline" disabled={busy} onClick={() => setPending(undefined)} data-testid="own-sessions-keep">{words.keep}</Button>
            <Button variant="destructive" disabled={busy} onClick={() => void end()} data-testid="own-sessions-confirm-signout">{busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Signing out…" : words.go}</Button>
          </DialogFooter>
        </>}
      </DialogContent>
    </Dialog>
  </section>;
}
