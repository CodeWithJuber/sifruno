import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { CircleCheck, Info, LoaderCircle, LockKeyhole, Plus, RefreshCw, Search, UserRound, Users } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { dateLabel } from "@/lib/api";
import type { Resource } from "@/lib/api";
import {
  ACCOUNT_RECOVERY_REQUIRED, AccountsApiError, createAccount, getAccounts, getAccountsCapability, getAccountsSession,
  hasNoWebsite, loginAccountsSession, setAccountState, validAccountDomain, validAccountReason, getAccountsWebPreview,
} from "@/lib/accounts-api";
import type { Account, AccountsCapability, AccountsSession } from "@/lib/accounts-api";
import { AccountsWebPreviewError, PreviewRequestGate } from "@/lib/accounts-web-preview";
import type { AccountsWebPreview } from "@/lib/accounts-web-preview";
import { RetryButton } from "@/components/retry-button";

interface PendingStateChange { accountId: string; state: "active" | "suspended"; reason: string }
const accountError = (error: unknown) => error instanceof AccountsApiError ? error.message : "The panel could not confirm the change. Your form values are kept.";
const stateLabel = (state: Account["state"]) => state.replaceAll("_", " ");
const utf8Bytes = (value: string) => new TextEncoder().encode(value.trim()).length;
// The server keeps a reason of up to 500 bytes on one line. A plain letter is
// one byte; an accented or non-Latin letter is two or more, so the counter
// under the field counts what is used, not letters.
const reasonRule = "Write a reason on one line. It holds 500 plain letters; accented and non-Latin letters take more room.";
// The service that changes hosting accounts is the one the Server page lists
// as "Panel helper", so the same name is used here.
function capabilityCopy(capability: AccountsCapability, fresh: boolean): string {
  if (!fresh) return "Checking again whether hosting accounts can be changed. Changes wait until the list is fresh.";
  if (capability.available) return "Hosting accounts can be changed.";
  if (capability.reason === ACCOUNT_RECOVERY_REQUIRED) return "A hosting account needs recovery. The list stays readable; changes are off until it is reviewed.";
  if (capability.reason === "linux_broker_not_configured") return "This panel is not connected to the Panel helper, so hosting accounts cannot be made or changed here.";
  if (capability.reason === "linux_broker_unavailable") return "The Panel helper does not answer, so no change can be confirmed. Check again in a moment, or see it on the Server page.";
  return "Whether hosting accounts can be changed could not be confirmed. Check again before changing them.";
}

// An error as the panel shows it: what happened (the action that failed),
// why (the message the page already had), what to do next, and the error's
// code and status under "Technical details". The API client's messages stay
// as they are; the next step follows from the status.
function nextStep(status: number, code: string): string {
  if (status === 401) return "Sign in again.";
  if (status === 403) return "Reload the page, sign in again, then try again.";
  if (status === 404) return "Refresh the list and choose the hosting account again.";
  if (status === 409) return "Refresh the list, check the hosting account, then try again.";
  if (status === 422) return "Check the username, domain and reason, then try again.";
  if (status === 429) return "Wait a minute before signing in again.";
  if (status === 503) return "Check on the Server page that the Panel helper runs, then refresh the list.";
  if (status === 0 && code === "invalid_response") return "Reload the page. If it happens again, the panel and the server may be different versions.";
  if (status === 0) return "Check that Sifruno is running and this computer is online, then refresh.";
  return "Refresh the list and try again.";
}
function accountProblem(message: string, what: string, failure?: unknown, next?: string): Problem {
  if (failure instanceof AccountsApiError || failure instanceof AccountsWebPreviewError) {
    return { what, why: message, next: next ?? nextStep(failure.status, failure.code), technical: `${failure.code}${failure.status ? ` · status ${failure.status}` : ""}`, status: failure.status };
  }
  return { what, why: message, next: next ?? "Refresh the list and try again.", technical: failure === undefined ? "Checked in this browser; nothing was sent to the server." : "The page could not read the failure.", status: 0 };
}

const panel = "rounded-lg border border-border bg-card";
const dialogClass = "fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[min(32rem,calc(100vw-2rem))] overflow-auto overscroll-contain rounded-lg border border-border bg-popover p-6 text-popover-foreground shadow-lg backdrop:overflow-hidden backdrop:overscroll-contain backdrop:bg-black/30";
const stateTone: Record<Account["state"], "success" | "outline" | "destructive"> = { active: "success", suspended: "outline", recovery_required: "destructive" };
const Busy = ({ when }: { when: boolean }) => when ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : null;

export default function Accounts({ revision, active, onStatus }: { revision: number; active: boolean; onStatus: (value: Resource<unknown>) => void }) {
  const [session, setSession] = useState<AccountsSession>();
  const [capability, setCapability] = useState<AccountsCapability>();
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [hasFreshList, setHasFreshList] = useState(false);
  const [hasFreshCapability, setHasFreshCapability] = useState(false);
  const [selectedId, setSelectedId] = useState<string>();
  const [accessKey, setAccessKey] = useState("");
  const [username, setUsername] = useState("");
  const [domain, setDomain] = useState("");
  const [createReason, setCreateReason] = useState("");
  const [query, setQuery] = useState("");
  const [pending, setPending] = useState<PendingStateChange>();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [sessionAttempt, setSessionAttempt] = useState(0);
  const [refreshAttempt, setRefreshAttempt] = useState(0);
  const stateDialog = useRef<HTMLDialogElement>(null);
  const createDialog = useRef<HTMLDialogElement>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const dialogReturnFocus = useRef<HTMLElement | null>(null);
  // Each error message the page shows, with what failed and the codes behind
  // it; say() files one and hands the message back for setError.
  const problems = useRef(new Map<string, Problem>());
  const say = useCallback((message: string, what: string, failure?: unknown, next?: string) => { problems.current.set(message, accountProblem(message, what, failure, next)); return message; }, []);
  const problemFor = (message: string): Problem => problems.current.get(message) ?? { what: "The account action did not finish.", why: message, next: "Refresh the list and try again.", technical: "", status: 0 };

  const [webPreview, setWebPreview] = useState<AccountsWebPreview>();
  const [previewError, setPreviewError] = useState<string>();
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewOpen, setPreviewOpen] = useState(false);
  const previewGate = useRef(new PreviewRequestGate());
  const previewBusyRef = useRef(false);
  const previewTriggerRef = useRef<HTMLSpanElement>(null);
  const previewDismissFocus = useRef(false);
  // Update the comparison identity during render so late callbacks cannot win
  // the interval between a changed prop/state commit and effect cleanup.
  const previewContext = JSON.stringify([active, revision, session, refreshAttempt, sessionAttempt, busy, hasFreshList, hasFreshCapability, capability, accounts]);
  const previewContextRef = useRef(previewContext);
  previewContextRef.current = previewContext;
  const invalidatePreview = useCallback(() => {
    previewGate.current.invalidate(); previewBusyRef.current = false;
    setWebPreview(undefined); setPreviewError(undefined); setPreviewLoading(false); setPreviewOpen(false);
  }, []);
  useEffect(() => { invalidatePreview(); return () => previewGate.current.invalidate(); }, [previewContext, invalidatePreview]);

  const selected = accounts.find((account) => account.id === selectedId);
  const authenticated = session?.authenticated === true;
  useEffect(() => {
    if (!previewDismissFocus.current || previewOpen || previewLoading) return;
    previewDismissFocus.current = false;
    if (active && authenticated && !busy) previewTriggerRef.current?.querySelector("button")?.focus();
  }, [previewOpen, previewLoading, active, authenticated, busy]);
  const recoveryBlocked = capability?.reason === ACCOUNT_RECOVERY_REQUIRED || accounts.some((account) => account.state === "recovery_required");
  const mutationContextValid = Boolean(active && authenticated && capability?.available && hasFreshCapability && hasFreshList && !recoveryBlocked);
  const canMutate = mutationContextValid && !busy;
  const usernameValid = /^[a-z][a-z0-9_]{2,31}$/.test(username.trim());
  const stateCount = (state: Account["state"]) => accounts.filter((account) => account.state === state).length;
  const createReasonBytes = utf8Bytes(createReason);
  const createReasonValid = validAccountReason(createReason);
  const domainValid = validAccountDomain(domain);
  const filtered = useMemo(() => {
    const term = query.trim().toLowerCase();
    if (!term) return accounts;
    return accounts.filter((account) => [account.username, account.domain, account.home, account.public_html, String(account.uid), String(account.gid), account.state].some((value) => value.toLowerCase().includes(term)));
  }, [accounts, query]);

  const fail = useCallback((failure: unknown, what: string) => {
    setError(say(accountError(failure), what, failure));
    setHasFreshList(false);
    if (failure instanceof AccountsApiError && failure.status === 401) {
      setSession({ authenticated: false });
      setCapability(undefined);
      setHasFreshCapability(false);
    }
  }, [say]);

  const reload = useCallback(async (live?: () => boolean) => {
    const isLive = () => live?.() !== false;
    invalidatePreview();
    setBusy("Checking your session");
    setHasFreshList(false);
    setHasFreshCapability(false);
    try {
      const nextSession = await getAccountsSession();
      if (!isLive()) return;
      setSession(nextSession);
      setError(undefined);
      if (!nextSession.authenticated) {
        setCapability(undefined);
        setHasFreshCapability(false);
        setAccounts([]);
        setSelectedId(undefined);
        return;
      }
      const nextCapability = await getAccountsCapability();
      if (!isLive()) return;
      setCapability(nextCapability);
      setHasFreshCapability(true);
      if (!nextCapability.available && nextCapability.reason !== ACCOUNT_RECOVERY_REQUIRED) {
        setAccounts([]);
        setSelectedId(undefined);
        return;
      }
      const result = await getAccounts();
      if (!isLive()) return;
      setAccounts(result.items);
      setSelectedId((current) => result.items.some((account) => account.id === current) ? current : result.items[0]?.id);
      setHasFreshList(true);
      setLoadedAt(new Date());
    } catch (failure) {
      if (isLive()) fail(failure, "The account list could not be loaded.");
    } finally {
      if (isLive()) setBusy(undefined);
    }
  }, [fail, invalidatePreview]);

  useEffect(() => {
    if (!active) { setAccessKey(""); return; }
    let live = true;
    void reload(() => live);
    return () => { live = false; };
  }, [active, revision, sessionAttempt, refreshAttempt, reload]);

  useEffect(() => { onStatus({ data: session, loading: Boolean(busy), error, loadedAt }); }, [session, busy, error, loadedAt, onStatus]);
  useEffect(() => {
    if (!session?.authenticated) return;
    const timer = setTimeout(() => {
      setSession({ authenticated: false });
      setError(say("Your session ended. Your draft is kept; any confirmation and its reason were cleared.", "Your sign-in ended.", undefined, "Sign in again."));
    }, Math.max(0, Date.parse(session.expires_at) - Date.now()));
    return () => clearTimeout(timer);
  }, [session, say]);
  useEffect(() => {
    if (mutationContextValid) return;
    for (const ref of [createDialog, stateDialog]) if (ref.current?.open) ref.current.close();
    setCreateOpen(false); setPending(undefined);
    dialogReturnFocus.current = null;
  }, [mutationContextValid]);
  useEffect(() => {
    if (pending && pending.accountId !== selectedId) setPending(undefined);
  }, [pending, selectedId]);
  useEffect(() => {
    if (mutationContextValid && pending && stateDialog.current && !stateDialog.current.open) stateDialog.current.showModal();
    else if (!pending && stateDialog.current?.open) stateDialog.current.close();
  }, [mutationContextValid, pending]);
  useEffect(() => {
    if (mutationContextValid && createOpen && createDialog.current && !createDialog.current.open) createDialog.current.showModal();
    else if (!createOpen && createDialog.current?.open) createDialog.current.close();
  }, [mutationContextValid, createOpen]);
  useEffect(() => {
    if (active && authenticated && !busy && !createOpen && !pending && dialogReturnFocus.current) {
      if (dialogReturnFocus.current.isConnected) dialogReturnFocus.current.focus();
      dialogReturnFocus.current = null;
    }
  }, [active, authenticated, busy, createOpen, pending]);
  const rememberDialogTrigger = () => { dialogReturnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null; };

  async function login(event: React.FormEvent) {
    event.preventDefault();
    if (busy || !accessKey.trim()) return;
    const key = accessKey;
    setAccessKey("");
    invalidatePreview();
    setBusy("Signing in"); setError(undefined); setNotice(undefined);
    try {
      const nextSession = await loginAccountsSession(key);
      if (!nextSession.authenticated) throw new AccountsApiError(401, "unauthorized", "The access key was not accepted.");
      setSession(nextSession);
      setCapability(undefined);
      setHasFreshCapability(false);
      setHasFreshList(false);
      const nextCapability = await getAccountsCapability();
      setCapability(nextCapability);
      setHasFreshCapability(true);
      if (nextCapability.available || nextCapability.reason === ACCOUNT_RECOVERY_REQUIRED) {
        const result = await getAccounts();
        setAccounts(result.items);
        setSelectedId((current) => result.items.some((account) => account.id === current) ? current : result.items[0]?.id);
        setHasFreshList(true);
      } else {
        setAccounts([]); setSelectedId(undefined);
      }
      setLoadedAt(new Date());
    } catch (failure) { fail(failure, "You were not signed in."); }
    finally { setBusy(undefined); }
  }

  async function create(event: React.FormEvent) {
    event.preventDefault();
    if (busy || !canMutate) return;
    const cleanUsername = username.trim();
    const cleanDomain = domain.trim();
    const cleanReason = createReason.trim();
    if (!/^[a-z][a-z0-9_]{2,31}$/.test(cleanUsername)) { setError(say("Use 3–32 lowercase letters, digits or underscores, starting with a letter.", "The hosting account was not created.", undefined, "Correct the username, then try again.")); document.getElementById("account-username")?.focus(); return; }
    if (!validAccountDomain(cleanDomain)) { setError(say("Enter a lowercase domain such as example.com, with no trailing dot and no IP address.", "The hosting account was not created.", undefined, "Correct the domain, then try again.")); document.getElementById("account-domain")?.focus(); return; }
    if (!validAccountReason(cleanReason)) { setError(say(reasonRule, "The hosting account was not created.", undefined, "Shorten the reason or put it on one line, then try again.")); document.getElementById("account-create-reason")?.focus(); return; }
    if (!cleanDomain || !cleanReason || !session?.authenticated || !capability?.available || recoveryBlocked) return;
    invalidatePreview();
    setBusy("Creating the hosting account"); setError(undefined); setNotice(undefined);
    try {
      const account = await createAccount({ username: cleanUsername, domain: cleanDomain, reason: cleanReason }, session.csrf_token);
      setAccounts((items) => [...items.filter((item) => item.id !== account.id), account]);
      setSelectedId(account.id); setUsername(""); setDomain(""); setCreateReason(""); setCreateOpen(false);
      setNotice(`Created the hosting account ${account.username}.`); setLoadedAt(new Date());
    } catch (failure) { fail(failure, "The hosting account was not created."); }
    finally { setBusy(undefined); }
  }

  async function confirmStateChange(event: React.FormEvent) {
    event.preventDefault();
    if (!pending || !session?.authenticated || !canMutate || !pending.reason.trim() || busy) return;
    if (!validAccountReason(pending.reason)) { setError(say(reasonRule, "The hosting account was not changed.", undefined, "Shorten the reason or put it on one line, then confirm again.")); document.getElementById("account-state-reason")?.focus(); return; }
    if (recoveryBlocked) { setError(say("Changes are off while a hosting account needs recovery.", "The hosting account was not changed.", undefined, "Resolve the recovery, then refresh the list.")); return; }
    const current = accounts.find((account) => account.id === pending.accountId);
    if (!current) { setError(say("This hosting account is no longer in the list.", "The hosting account was not changed.", undefined, "Refresh the list and choose the hosting account again.")); return; }
    invalidatePreview();
    setBusy("Updating account state"); setError(undefined); setNotice(undefined);
    try {
      const account = await setAccountState(current, pending.state, pending.reason.trim(), session.csrf_token);
      setAccounts((items) => items.map((item) => item.id === account.id ? account : item));
      setPending(undefined); setNotice(`${account.username} is ${stateLabel(account.state)}.${account.mailboxes_pending ? ` The mail server did not answer, so its mailboxes may still ${account.state === "suspended" ? "sign in and send email" : "be locked"}; the server tries again every minute.` : ""}`); setLoadedAt(new Date());
    } catch (failure) {
      fail(failure, "The hosting account was not changed.");
      const detail = accountError(failure).replaceAll("Your form values are kept", "Your creation draft is kept").replaceAll("your form values are kept", "your creation draft is kept");
      setError(say(`${detail} The change could not be confirmed, so the confirmation and its reason were cleared. Refresh the list, then start again with a new reason.`, "The hosting account was not changed.", failure));
    }
    finally { setBusy(undefined); }
  }

  async function requestWebPreview() {
    if (!active || !authenticated || busy || previewBusyRef.current) return;
    previewBusyRef.current = true;
    const identity = previewContextRef.current;
    const request = previewGate.current.begin();
    const current = () => request.current() && previewContextRef.current === identity;
    setWebPreview(undefined); setPreviewError(undefined); setPreviewOpen(true); setPreviewLoading(true);
    try {
      const result = await getAccountsWebPreview(request.signal);
      if (current()) setWebPreview(result);
    } catch (failure) {
      if (!current()) return;
      const detail = say(failure instanceof AccountsWebPreviewError ? failure.message : "The preview could not be read. Check the connection, then try again.", "The web configuration preview could not be read.", failure);
      setPreviewError(detail);
      if (failure instanceof AccountsWebPreviewError && failure.status === 401) {
        setSession({ authenticated: false }); setCapability(undefined); setHasFreshCapability(false); setHasFreshList(false);
        setError(detail);
      } else if (failure instanceof AccountsWebPreviewError && failure.status === 409) {
        setHasFreshList(false); setError(detail);
      }
    } finally { if (current()) { previewBusyRef.current = false; setPreviewLoading(false); } }
  }

  return <div className="@container flex w-full max-w-[90rem] min-w-0 flex-col gap-4" data-testid="accounts-view">
    {error && !pending && !createOpen && <ProblemAlert problem={problemFor(error)} testId="accounts-problem" />}
    {notice && <Alert variant="success" role="status"><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{notice}</AlertTitle></Alert>}
    {!session ? <section className={`${panel} max-w-xl p-5`} aria-label="Your session">
      <div role="status" className="text-sm text-foreground">{busy ? `${busy}…` : error ? "Your session could not be checked." : "Checking your session…"}</div>
      {error && <RetryButton size="default" className="mt-3" onRetry={() => setSessionAttempt((attempt) => attempt + 1)} retrying={Boolean(busy)} />}
    </section> : !authenticated ? <section className={`${panel} max-w-xl p-5`} aria-labelledby="accounts-sign-in-heading">
      <div className="flex items-start gap-4">
        <LockKeyhole className="size-6 shrink-0 text-primary" aria-hidden="true" />
        <div className="min-w-0"><h2 id="accounts-sign-in-heading">Sign in with the access key</h2><div className="mt-2 text-sm text-muted-foreground wrap-anywhere">On the server: <code translate="no" className="wrap-anywhere">sudo cat /var/lib/sifpanel/state/operator/access.key</code></div></div>
      </div>
      <form onSubmit={login} data-testid="operator-login" className="mt-6 flex flex-col items-start gap-3">
        <label htmlFor="accounts-access-key" className="text-sm font-medium text-foreground">Access key</label>
        <Input id="accounts-access-key" name="access-key" type="password" value={accessKey} onChange={(event) => setAccessKey(event.target.value)} required autoComplete="current-password" spellCheck={false} translate="no" disabled={Boolean(busy)} className="max-w-sm" />
        <Button type="submit" disabled={Boolean(busy)}><Busy when={busy === "Signing in"} />Sign in</Button>
      </form>
      <div className="mt-5 text-xs text-muted-foreground">Cleared when you sign in; never kept in this browser.</div>
    </section> : <>
      {/* Only a service that is not ready is worth a line here. */}
      {capability && (!capability.available || !hasFreshCapability) && <Alert variant="info" role={capability.available ? "status" : "alert"} data-testid="accounts-capability">
        <Info aria-hidden="true" />
        <AlertTitle className="wrap-anywhere">{capabilityCopy(capability, hasFreshCapability)}</AlertTitle>
        {!capability.available && capability.reason !== ACCOUNT_RECOVERY_REQUIRED && <AlertDescription><Button variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => { invalidatePreview(); setRefreshAttempt((value) => value + 1); }}><RefreshCw aria-hidden="true" />Check again</Button></AlertDescription>}
      </Alert>}
      <details className={`${panel} min-w-0 p-4`} data-testid="accounts-web-preview">
        <summary className="w-fit cursor-pointer text-sm font-medium text-foreground"><span id="accounts-preview-heading">Web configuration preview</span></summary>
        <div className="mt-3 flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-0 flex-1 basis-64 text-sm text-muted-foreground">What the web server would be given for every hosting account. Nothing is applied.</div>
          <span className="shrink-0" ref={previewTriggerRef}><Button variant="outline" size="sm" disabled={!active || !authenticated || Boolean(busy) || previewLoading} onClick={() => void requestWebPreview()}><Busy when={previewLoading} />{previewLoading ? "Reading web preview…" : "Preview web configuration"}</Button></span>
        </div>
        {previewOpen && <div className="mt-3 flex flex-col items-start gap-3 border-t border-border pt-3 text-sm" aria-live="polite" aria-busy={previewLoading}>
          {previewLoading && <div role="status" className="text-foreground">Reading the preview…</div>}
          {previewError && <ProblemAlert problem={problemFor(previewError)} testId="accounts-preview-problem" />}
          {webPreview && <>
            <div role="status" className="text-foreground">Preview read just now; it can change.</div>
            <dl className="grid w-full gap-3 @xl:grid-cols-2">
              <div className="flex min-w-0 flex-col gap-1"><dt className="text-xs text-muted-foreground">Profile</dt><dd className="wrap-anywhere text-foreground">{webPreview.profile}</dd></div>
              <div className="flex min-w-0 flex-col gap-1"><dt className="text-xs text-muted-foreground">Hosting accounts in this preview</dt><dd className="text-foreground">{webPreview.accounts} total · {webPreview.active_accounts} active · {webPreview.suspended_accounts} suspended</dd></div>
            </dl>
            <details className="w-full">
              <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">Technical details</summary>
              <dl className="mt-2 grid gap-3">
                <div className="flex min-w-0 flex-col gap-1"><dt className="text-xs text-muted-foreground">Profile SHA-256</dt><dd><code className="font-mono text-xs break-all text-foreground">{webPreview.profile_sha256}</code></dd></div>
                <div className="flex min-w-0 flex-col gap-1"><dt className="text-xs text-muted-foreground">Snapshot SHA-256</dt><dd><code className="font-mono text-xs break-all text-foreground">{webPreview.snapshot_sha256}</code></dd></div>
                <div className="flex min-w-0 flex-col gap-1"><dt className="text-xs text-muted-foreground">Bundle SHA-256</dt><dd><code className="font-mono text-xs break-all text-foreground">{webPreview.bundle_sha256}</code></dd></div>
              </dl>
            </details>
            <details className="w-full">
              <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">Generated artifact metadata ({webPreview.files.length})</summary>
              <ul className="m-0 mt-2 list-none p-0">{webPreview.files.map((file) => <li key={file.path} className="flex min-w-0 flex-col gap-1 border-t border-border py-3">
                <strong className="font-medium wrap-anywhere text-foreground">{file.path}</strong>
                <span className="text-xs text-muted-foreground">{file.bytes.toLocaleString()} bytes · mode {file.mode.toString(8).padStart(4, "0")}</span>
                <code className="font-mono text-xs break-all text-muted-foreground">{file.sha256}</code>
              </li>)}</ul>
            </details>
          </>}
          <Button variant="ghost" size="sm" onClick={() => { previewDismissFocus.current = true; invalidatePreview(); }}>Close the preview</Button>
        </div>}
      </details>
      {(capability?.available || capability?.reason === ACCOUNT_RECOVERY_REQUIRED) && <>
        {recoveryBlocked && <Alert variant="destructive" data-testid="accounts-recovery"><Info aria-hidden="true" /><AlertTitle className="wrap-anywhere">A hosting account needs recovery. Changes are off until it is resolved.</AlertTitle></Alert>}
        {capability.available && !hasFreshList && <Alert variant="info" role="status"><Info aria-hidden="true" /><AlertTitle className="wrap-anywhere">The list is not current. Refresh it before changing hosting accounts.</AlertTitle></Alert>}
        <section className="flex flex-wrap items-center justify-between gap-x-5 gap-y-3" aria-label="Hosting accounts summary">
          <div className="min-w-0">
            <div className="text-sm text-muted-foreground wrap-anywhere tabular-nums">{hasFreshList ? <><strong className="font-semibold text-foreground">{accounts.length}</strong> {accounts.length === 1 ? "hosting account" : "hosting accounts"} · {stateCount("active")} active · {stateCount("suspended")} suspended{stateCount("recovery_required") > 0 && <> · {stateCount("recovery_required")} need recovery</>}</> : busy ? "Refreshing…" : accounts.length ? `${accounts.length} hosting accounts from the last read · refresh the list` : "Not loaded · refresh the list"}</div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="outline" disabled={Boolean(busy)} onClick={() => { invalidatePreview(); setError(undefined); setRefreshAttempt((value) => value + 1); }}><RefreshCw aria-hidden="true" />Refresh</Button>
            <Button disabled={!canMutate} onClick={() => { if (!canMutate) return; rememberDialogTrigger(); setError(undefined); setCreateOpen(true); }}><Plus aria-hidden="true" />New hosting account</Button>
          </div>
        </section>
        <div className="grid min-w-0 items-start gap-4 @4xl:grid-cols-[minmax(16rem,20rem)_minmax(0,1fr)]">
          <section className={`${panel} min-w-0`} aria-labelledby="accounts-list-heading">
            <div className="flex items-baseline justify-between gap-3 p-4 pb-3"><h2 id="accounts-list-heading" className="text-sm">All hosting accounts</h2>{hasFreshList && <span className="text-sm text-muted-foreground">{filtered.length}{query.trim() && <> of {accounts.length}</>}</span>}</div>
            <div className="relative mx-3 mb-3">
              <Search className="pointer-events-none absolute top-1/2 inset-s-3 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
              <Input type="search" aria-label="Search hosting accounts" value={query} onChange={(event) => setQuery(event.target.value)} placeholder="Username, domain, UID or home folder…" autoComplete="off" spellCheck={false} className="ps-9" />
            </div>
            <ul className="m-0 flex max-h-120 list-none flex-col gap-1 overflow-y-auto overscroll-contain px-2 pb-2" aria-labelledby="accounts-list-heading">
              {filtered.map((account) => <li key={account.id}>
                <button type="button" className="flex w-full min-w-0 items-start gap-3 rounded-lg border-s-2 border-transparent px-3 py-3 text-start text-sm text-foreground hover:bg-muted disabled:cursor-default disabled:hover:bg-transparent aria-[current=true]:border-primary aria-[current=true]:bg-secondary pointer-coarse:min-h-12" aria-current={selectedId === account.id ? "true" : undefined} disabled={Boolean(busy)} onClick={() => setSelectedId(account.id)}>
                  <UserRound className="translate-y-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                  <span className="flex min-w-0 flex-1 flex-col gap-1"><span className="font-medium wrap-anywhere" translate="no">{account.username}</span><span className="text-xs text-muted-foreground wrap-anywhere" translate="no">{account.domain}</span><span className="text-xs text-muted-foreground">UID {account.uid} · GID {account.gid}</span>{hasNoWebsite(account) && <span className="text-xs font-medium text-muted-foreground" data-testid="account-not-website">Not a website</span>}</span>
                  <Badge variant={stateTone[account.state]} className="shrink-0 capitalize">{stateLabel(account.state)}</Badge>
                </button>
              </li>)}
            </ul>
            {!filtered.length && <div className="flex flex-col items-start gap-2 px-4 pb-4 text-sm text-muted-foreground" data-testid="accounts-empty">{!hasFreshList ? <span>{busy ? "Loading…" : "Not loaded. Refresh the list."}</span> : accounts.length ? <><span>No match.</span><Button variant="link" className="h-auto p-0" onClick={() => setQuery("")}>Clear search</Button></> : <span>No hosting accounts yet.</span>}</div>}
          </section>
          {selected ? <section className={`${panel} min-w-0`} aria-labelledby="account-detail-heading" data-testid="account-details" data-account-id={selected.id} data-revision={selected.revision}>
            <div className="flex flex-wrap items-start justify-between gap-3 p-4">
              <div className="min-w-0">
                <span className="text-xs text-muted-foreground">Hosting account{!hasFreshList && " · refresh the list"}</span>
                <h2 id="account-detail-heading" className="mt-1 wrap-anywhere" translate="no">{selected.username}</h2>
                <div className="mt-1 text-sm text-muted-foreground wrap-anywhere" translate="no">{selected.domain}</div>
                {hasNoWebsite(selected) && <div className="mt-1 text-sm font-medium text-muted-foreground" data-testid="account-detail-not-website">Not a website</div>}
              </div>
              <Badge variant={stateTone[selected.state]} className="capitalize">{stateLabel(selected.state)}</Badge>
            </div>
            <dl className="grid gap-4 px-4 pb-4 grid-cols-2 @2xl:grid-cols-3">
              {([["UID", selected.uid], ["GID", selected.gid], ["Revision", selected.revision], ["Home", selected.home], ["Public HTML", selected.public_html], ["Updated", dateLabel(selected.updated_at)]] as const).map(([term, value]) => <div key={term} className="flex min-w-0 flex-col gap-1"><dt className="text-xs text-muted-foreground">{term}</dt><dd className="text-sm wrap-anywhere text-foreground"><bdi>{value}</bdi></dd></div>)}
            </dl>
            {selected.state !== "recovery_required" && <div className="border-t border-border p-4"><Button variant={selected.state === "active" ? "destructive" : "outline"} disabled={!canMutate} onClick={() => { if (!canMutate) return; rememberDialogTrigger(); setError(undefined); setPending({ accountId: selected.id, state: selected.state === "active" ? "suspended" : "active", reason: "" }); }}>{selected.state === "active" ? "Suspend hosting account" : "Activate hosting account"}</Button></div>}
            {selected.state === "recovery_required" && <div className="border-t border-border p-4 text-sm text-foreground" role="status">This hosting account needs recovery. It cannot be suspended or activated until then.</div>}
          </section> : <Empty className={`${panel} items-start p-6 text-start`} data-testid="account-details-empty">
            <EmptyHeader className="items-start text-start">
              <EmptyMedia variant="icon"><Users aria-hidden="true" /></EmptyMedia>
              <EmptyTitle>{!hasFreshList ? "Not loaded" : accounts.length ? "Choose a hosting account" : "No hosting accounts yet"}</EmptyTitle>
              <EmptyDescription className="text-start">{!hasFreshList ? "Refresh the list first." : "Its user ID, home folder and state show here."}</EmptyDescription>
            </EmptyHeader>
          </Empty>}
        </div>
      </>}
    </>}
    {busy && <div className="text-xs text-muted-foreground" role="status">{busy}…</div>}
    <dialog ref={createDialog} className={dialogClass} aria-labelledby="account-create-title" aria-describedby="account-create-description" onClose={() => setCreateOpen(false)} onCancel={(event) => { if (busy) event.preventDefault(); else setCreateOpen(false); }}>
      <h2 id="account-create-title" className="pb-2">New hosting account</h2>
      <div id="account-create-description" className="mb-4 text-sm text-muted-foreground wrap-anywhere">With its own home folder. No website, DNS or email is set up.</div>
      <form onSubmit={create} data-testid="account-create-form" className="flex flex-col gap-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-2">
            <label htmlFor="account-username" className="text-sm font-medium text-foreground">Username</label>
            <Input id="account-username" value={username} onChange={(event) => setUsername(event.target.value)} required aria-invalid={Boolean(username.trim()) && !usernameValid} maxLength={32} minLength={3} pattern="[a-z][a-z0-9_]{2,31}" autoCapitalize="none" autoComplete="off" spellCheck={false} disabled={Boolean(busy)} aria-describedby="account-username-help" />
            <div id="account-username-help" className={`text-xs ${Boolean(username.trim()) && !usernameValid ? "text-destructive" : "text-muted-foreground"}`}>{Boolean(username.trim()) && !usernameValid ? "Use 3–32 lowercase letters, digits or underscores, starting with a letter." : "3–32 lowercase letters, digits or underscores."}</div>
          </div>
          <div className="flex min-w-0 flex-col gap-2">
            <label htmlFor="account-domain" className="text-sm font-medium text-foreground">Domain</label>
            <Input id="account-domain" value={domain} onChange={(event) => setDomain(event.target.value)} placeholder="example.com…" required maxLength={253} translate="no" autoCapitalize="none" autoComplete="off" spellCheck={false} disabled={Boolean(busy)} aria-invalid={Boolean(domain.trim()) && !domainValid} aria-describedby="account-domain-help" />
            <div id="account-domain-help" className={`text-xs ${Boolean(domain.trim()) && !domainValid ? "text-destructive" : "text-muted-foreground"}`}>{Boolean(domain.trim()) && !domainValid ? "Use lowercase DNS labels (2 or more), without a trailing dot or IP address." : "A note only: no website or DNS is set up for it."}</div>
          </div>
        </div>
        <div className="flex min-w-0 flex-col gap-2">
          <label htmlFor="account-create-reason" className="text-sm font-medium text-foreground">Reason</label>
          <Textarea id="account-create-reason" value={createReason} onChange={(event) => setCreateReason(event.target.value)} required maxLength={500} rows={2} disabled={Boolean(busy)} aria-invalid={Boolean(createReason.trim()) && !createReasonValid} aria-describedby="account-create-reason-help" className="text-sm" />
          <div id="account-create-reason-help" className={`text-xs ${Boolean(createReason.trim()) && !createReasonValid ? "text-destructive" : "text-muted-foreground"}`}><span className="tabular-nums">{createReasonBytes} of 500</span> used</div>
        </div>
        {error && <ProblemAlert problem={problemFor(error)} testId="account-create-problem" />}
        <div className="flex flex-wrap justify-end gap-2"><Button type="button" variant="ghost" disabled={Boolean(busy)} onClick={() => setCreateOpen(false)}>Cancel</Button><Button type="submit" disabled={!canMutate}><Busy when={busy === "Creating the hosting account"} />Create hosting account</Button></div>
      </form>
    </dialog>
    <dialog ref={stateDialog} className={dialogClass} aria-labelledby="account-state-title" onClose={() => setPending(undefined)} onCancel={(event) => { if (busy) event.preventDefault(); else setPending(undefined); }}>
      {pending && (() => {
        const account = accounts.find((item) => item.id === pending.accountId);
        return <form onSubmit={confirmStateChange} className="flex flex-col gap-3">
          <h2 id="account-state-title">{pending.state === "suspended" ? "Suspend this hosting account?" : "Activate this hosting account?"}</h2>
          <div className="text-sm text-foreground wrap-anywhere">{account ? <><strong className="font-semibold">{account.username}</strong> · {account.domain} · current revision {account.revision}</> : "This hosting account is no longer in the list."}</div>
          {/* Suspending a hosting account is the same change as Suspend website: its
              website stops answering and its processes end. Databases and email are
              left alone, and a customer login is a separate thing. */}
          <div className="flex flex-col gap-2 text-sm text-muted-foreground wrap-anywhere" data-testid="account-state-effect">{pending.state === "suspended" ? <>
            <div>If this hosting account has a website, the website stops: visitors see an error page at once. Its running processes end: PHP, cron jobs and open SFTP sessions. New sign-ins to it are blocked.</div>
            <div>Nothing is deleted. Its files, databases and email are not changed, and Activate brings it back. A customer login that can open its website can still sign in to the panel.</div>
          </> : <>
            <div>If this hosting account has a website, it answers visitors again. Sign-ins to it are allowed again.</div>
            <div>Its password stays locked and it has no shell.</div>
          </>}</div>
          {error && <ProblemAlert problem={problemFor(error)} testId="account-state-problem" />}
          <div className="flex min-w-0 flex-col gap-2">
            <label htmlFor="account-state-reason" className="text-sm font-medium text-foreground">Reason</label>
            <Textarea id="account-state-reason" value={pending.reason} onChange={(event) => setPending({ ...pending, reason: event.target.value })} required maxLength={500} rows={3} disabled={!canMutate} aria-invalid={Boolean(pending.reason.trim()) && !validAccountReason(pending.reason)} aria-describedby="account-state-reason-help" className="text-sm" />
            <div id="account-state-reason-help" className={`text-xs ${Boolean(pending.reason.trim()) && !validAccountReason(pending.reason) ? "text-destructive" : "text-muted-foreground"}`}><span className="tabular-nums">{utf8Bytes(pending.reason)} of 500</span> used</div>
          </div>
          <div className="mt-2 flex flex-wrap justify-end gap-2">{error && <Button type="button" variant="ghost" disabled={Boolean(busy)} onClick={() => { invalidatePreview(); setError(undefined); setRefreshAttempt((value) => value + 1); }}><RefreshCw aria-hidden="true" />Refresh</Button>}<Button type="button" variant="ghost" disabled={Boolean(busy)} onClick={() => setPending(undefined)}>Cancel</Button><Button type="submit" variant={pending.state === "suspended" ? "destructive" : "default"} disabled={!canMutate || !account}><Busy when={busy === "Updating account state"} />{`Confirm ${pending.state === "suspended" ? "suspension" : "activation"}`}</Button></div>
        </form>;
      })()}
    </dialog>
  </div>;
}
